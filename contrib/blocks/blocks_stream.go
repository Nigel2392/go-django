package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/elliotchance/orderedmap/v2"
)

var (
	_ Block           = (*StreamBlock)(nil)
	_ RenderableValue = (*StreamBlockValue)(nil)
)

type StreamBlockData struct {
	ID    uuid.UUID   `json:"id"`
	Type  string      `json:"type"`
	Data  interface{} `json:"data"`
	Order int         `json:"-"`
}

type JSONStreamBlockData struct {
	ID   uuid.UUID       `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type StreamBlock struct {
	*BaseBlock `json:"-"`
	Children   *orderedmap.OrderedMap[string, Block] `json:"-"`
	Min        int                                   `json:"-"`
	Max        int                                   `json:"-"`
}

func NewStreamBlock(opts ...func(*StreamBlock)) *StreamBlock {

	var l = &StreamBlock{
		BaseBlock: NewBaseBlock(),
		Children:  orderedmap.NewOrderedMap[string, Block](),
		Min:       -1,
		Max:       -1,
	}

	l.FormField = fields.CharField()

	for _, opt := range opts {
		opt(l)
	}

	return l
}

func (s *StreamBlock) ValueFromDB(value json.RawMessage) (interface{}, error) {
	var dataList = make([]JSONStreamBlockData, 0)
	if len(value) == 0 {
		return nil, nil
	}

	if err := json.Unmarshal(value, &dataList); err != nil {
		return nil, err
	}

	var errors = NewBlockErrors[int]()
	var data = newStreamBlockValue(s, make([]*StreamBlockData, 0, len(dataList)))
	for i, item := range dataList {
		var child, ok = s.Children.Get(item.Type)
		if !ok {
			logger.Warnf(context.Background(), "Unknown child block type: %s for StreamBlock %s", item.Type, s.Name())
			continue
		}

		var v, err = child.ValueFromDB(item.Data)
		data.V = append(data.V, &StreamBlockData{
			ID:    item.ID,
			Type:  item.Type,
			Order: i,
			Data:  v,
		})
		if err != nil {
			errors.AddError(i, err)
			continue
		}
	}

	if errors.HasErrors() {
		return data, errors
	}

	return data, nil
}

func (l *StreamBlock) MinNum() int {
	return l.Min
}

func (l *StreamBlock) MaxNum() int {
	return l.Max
}

func (l *StreamBlock) AddField(name string, block Block) {
	l.Children.Set(name, block)
	block.SetName(name)
}

func (m *StreamBlock) SetReadOnly(readonly bool) {
	m.BaseBlock.SetReadOnly(readonly)
	for head := m.Children.Front(); head != nil; head = head.Next() {
		head.Value.SetReadOnly(readonly)
	}
}

func (l *StreamBlock) makeError(err error) error {
	return err
}

func (l *StreamBlock) HasChanged(initial, data interface{}) bool {
	var initialArr, ok1 = initial.(*StreamBlockValue)
	var dataArr, ok2 = data.(*StreamBlockValue)
	if !ok1 && !ok2 {
		logger.Warnf(context.Background(),

			"StreamBlock HasChanged: both initial and data are not *StreamBlockValue (initial: %T, data: %T)", initial, data)
		return false
	}
	if len(initialArr.V) != len(dataArr.V) {
		return true
	}

	slices.SortFunc(initialArr.V, func(a, b *StreamBlockData) int {
		aStr, bStr := a.ID.String(), b.ID.String()
		switch {
		case aStr > bStr:
			return 1
		case bStr > aStr:
			return -1
		}
		return 0
	})
	slices.SortFunc(dataArr.V, func(a, b *StreamBlockData) int {
		aStr, bStr := a.ID.String(), b.ID.String()
		switch {
		case aStr > bStr:
			return 1
		case bStr > aStr:
			return -1
		}
		return 0
	})

	for i := range initialArr.V {
		if initialArr.V[i].ID != dataArr.V[i].ID || initialArr.V[i].Order != dataArr.V[i].Order {
			return true
		}
		var child, ok = l.Children.Get(initialArr.V[i].Type)
		if ok {
			if child.HasChanged(initialArr.V[i].Data, dataArr.V[i].Data) {
				// logger.Warnf("StreamBlock HasChanged: Child %q changed at index %d: %v != %v", initialArr.V[i].Type, i, initialArr.V[i].Data, dataArr.V[i].Data)
				return true
			}
		} else {
			if !reflect.DeepEqual(initialArr.V[i].Data, dataArr.V[i].Data) {
				// logger.Warnf("StreamBlock HasChanged: DeepEqual failed for unknown child type %q at index %d", initialArr.V[i].Type, i)
				return true
			}
		}
	}
	return false
}

func (b *StreamBlock) ValueOmittedFromData(ctx context.Context, data url.Values, files map[string][]filesystem.FileHeader, name string) bool {
	return !data.Has(fmt.Sprintf("%s--total", name))
}

func sortStreamBlocks(a, b *StreamBlockData) int {
	if a.Order < b.Order {
		return -1
	}
	if a.Order > b.Order {
		return 1
	}
	return 0
}

func (l *StreamBlock) ValueFromDataDict(ctx context.Context, d url.Values, files map[string][]filesystem.FileHeader, name string) (interface{}, []error) {
	var totalKey = fmt.Sprintf("%s--total", name)
	if !d.Has(totalKey) {
		return nil, []error{fmt.Errorf("Malformed form data, missing key %s", totalKey)} //lint:ignore ST1005 ignore this lint
	}

	var totalCount = 0
	var deletedCount = 0
	var totalValue = strings.TrimSpace(d.Get(totalKey))
	var total, err = strconv.Atoi(totalValue)
	if err != nil {
		return nil, []error{l.makeError(err)}
	}

	var errs = NewBlockErrors[int]()
	// var ordered = make(map[int]struct{})
	var data = newStreamBlockValue(l, make([]*StreamBlockData, 0, total))
	for i := 0; i < total; i++ {
		var deletedKey = fmt.Sprintf("%s-%d--deleted", name, i)
		if d.Has(deletedKey) {
			var deletedValue = strings.TrimSpace(d.Get(deletedKey))
			if deletedValue == "on" || deletedValue == "true" || deletedValue == "1" {
				deletedCount++
				continue
			}
		}

		var typeKey = fmt.Sprintf("%s-%d--type", name, i)
		if !d.Has(typeKey) {
			errs.AddError(i, fmt.Errorf("Missing type key: %s", typeKey)) //lint:ignore ST1005 ignore this lint
			continue
		}

		var typeValue = strings.TrimSpace(d.Get(typeKey))
		var child, ok = l.Children.Get(typeValue)
		if !ok {
			logger.Warnf(ctx, "Unknown child block type: %s for StreamBlock %s", typeValue, name)
			// error is not needed - maybe the block type was removed
			continue
		}

		var (
			key      = fmt.Sprintf("%s-%d", name, i)
			idKey    = fmt.Sprintf("%s-id-%d", name, i)
			orderKey = fmt.Sprintf("%s-order-%d", name, i)
			orderStr = d.Get(orderKey)
			idStr    = d.Get(idKey)
			id       uuid.UUID
		)

		if idStr != "" {
			id, err = uuid.Parse(idStr)
			if err != nil {
				errs.AddError(i, fmt.Errorf("Invalid UUID: %s", idStr)) //lint:ignore ST1005 ignore this lint
				continue
			}
		} else {
			id = uuid.New()
		}

		if orderStr == "" {
			errs.AddError(i, fmt.Errorf("Missing order key: %s", orderKey)) //lint:ignore ST1005 ignore this lint
			continue
		}

		var order int
		if order, err = strconv.Atoi(orderStr); err != nil {
			errs.AddError(i, fmt.Errorf("Invalid order: %s", orderStr)) //lint:ignore ST1005 ignore this lint
			continue
		}

		// if _, ok := ordered[order]; ok {
		// errs.AddError(i, fmt.Errorf("Duplicate order: %d", order)) //lint:ignore ST1005 ignore this lint
		// continue
		// }

		var value, e = child.ValueFromDataDict(ctx, d, files, key)
		if len(e) != 0 {
			errs.AddError(i, e...)
			continue
		}

		data.V = append(data.V, &StreamBlockData{
			ID:    id,
			Type:  typeValue,
			Data:  value,
			Order: order,
		})

		// ordered[order] = struct{}{}

		totalCount++
	}

	slices.SortStableFunc(
		data.V, sortStreamBlocks,
	)

	if totalCount+deletedCount != total {
		errs.AddNonBlockError(fmt.Errorf("Invalid number of items, expected %d, got %d", total, totalCount+deletedCount)) //lint:ignore ST1005 ignore this lint
	}

	if errs.HasErrors() {
		return data, []error{errs}
	}

	return data, nil
}

func (l *StreamBlock) ValueToGo(value interface{}) (interface{}, error) {
	if fields.IsZero(value) {
		return "", nil
	}
	var (
		valueArr *StreamBlockValue
		ok       bool
	)

	if valueArr, ok = value.(*StreamBlockValue); !ok {
		return value, fmt.Errorf("value must be of type StreamBlockValue, got %T", value)
	}

	var errs = NewBlockErrors[int]()
	var newData = newStreamBlockValue(l, make([]*StreamBlockData, 0, len(valueArr.V)))
	for i, lbVal := range valueArr.V {
		var child, ok = l.Children.Get(lbVal.Type)
		if !ok {
			continue // this really shouldn't happen
		}

		var childData, err = child.ValueToGo(lbVal.Data)
		if err != nil {
			errs.AddError(i, err)
			continue
		}

		newData.V = append(newData.V, &StreamBlockData{
			ID:    lbVal.ID,
			Type:  lbVal.Type,
			Order: lbVal.Order,
			Data:  childData,
		})
	}

	if errs.HasErrors() {
		return newData, errs
	}

	return newData, nil
}

//
//	func (l *StreamBlock) GetDefault() interface{} {
//		if l.Min > 0 {
//			var getDefault = l.Child.GetDefault
//			if l.Default != nil {
//				getDefault = l.Default
//			}
//
//			var data = make(StreamBlockData, l.Min)
//			for i := 0; i < l.Min; i++ {
//				data[i] = &StreamBlockValue{
//					ID:   uuid.New(),
//					Data: getDefault(),
//				}
//			}
//
//			return data
//		}
//		return make(StreamBlockData, 0)
//	}

func (l *StreamBlock) ValueToForm(value interface{}) interface{} {

	if fields.IsZero(value) {
		value = l.GetDefault()
	}

	var blockData *StreamBlockValue
	var ok bool
	if blockData, ok = value.(*StreamBlockValue); !ok {
		return value
	}

	var newData = newStreamBlockValue(l, make([]*StreamBlockData, 0, len(blockData.V)))
	for i := 0; i < len(blockData.V); i++ {
		var v = blockData.V[i]
		var child, ok = l.Children.Get(v.Type)
		if !ok {
			continue // this really shouldn't happen, but can after a migration that removed a block type
		}

		var lv = &StreamBlockData{
			ID:    v.ID,
			Order: v.Order,
			Type:  v.Type,
			Data:  child.ValueToForm(v.Data),
		}

		newData.V = append(newData.V, lv)
	}

	return newData
}

func (l *StreamBlock) Save(ctx context.Context, value interface{}) (interface{}, error) {
	if fields.IsZero(value) {
		return nil, nil
	}

	var blockData *StreamBlockValue
	var ok bool
	if blockData, ok = value.(*StreamBlockValue); !ok {
		return value, fmt.Errorf("value must be of type StreamBlockValue, got %T", value)
	}

	var errs = NewBlockErrors[int]()
	var newData = newStreamBlockValue(l, make([]*StreamBlockData, 0, len(blockData.V)))
	for i, lbVal := range blockData.V {
		var child, ok = l.Children.Get(lbVal.Type)
		if !ok {
			continue // this really shouldn't happen
		}

		var (
			err error
			v   = lbVal.Data
		)

		if saveable, ok := child.(SaveableBlock); ok {
			v, err = saveable.Save(ctx, v)
			if err != nil {
				errs.AddError(i, errors.Wrapf(err, "index %d", i))
				v = lbVal.Data
			}
		}

		newData.V = append(newData.V, &StreamBlockData{
			ID:    lbVal.ID,
			Type:  lbVal.Type,
			Order: lbVal.Order,
			Data:  v,
		})
	}

	if errs.HasErrors() {
		return newData, errs
	}

	return newData, nil
}

func (l *StreamBlock) Clean(ctx context.Context, value interface{}) (interface{}, error) {
	if fields.IsZero(value) {
		return nil, nil
	}

	var blockData *StreamBlockValue
	var ok bool
	if blockData, ok = value.(*StreamBlockValue); !ok {
		return value, fmt.Errorf("value must be of type StreamBlockValue, got %T", value)
	}

	var errs = NewBlockErrors[int]()
	var newData = newStreamBlockValue(l, make([]*StreamBlockData, 0, len(blockData.V)))
	for i, lbVal := range blockData.V {
		var child, ok = l.Children.Get(lbVal.Type)
		if !ok {
			continue // this really shouldn't happen
		}

		var v, err = child.Clean(ctx, lbVal.Data)
		if err != nil {
			errs.AddError(i, errors.Wrapf(err, "index %d", i))
			newData.V = append(newData.V, &StreamBlockData{
				ID:    lbVal.ID,
				Type:  lbVal.Type,
				Order: i,
				Data:  lbVal.Data,
			})
			continue
		}

		newData.V = append(newData.V, &StreamBlockData{
			ID:    lbVal.ID,
			Type:  lbVal.Type,
			Order: lbVal.Order,
			Data:  v,
		})
	}

	if errs.HasErrors() {
		return newData, errs
	}

	return newData, nil
}

func (l *StreamBlock) Validate(ctx context.Context, value interface{}) []error {

	errs := NewBlockErrors[int]()
	data, ok := value.(*StreamBlockValue)
	if !ok {
		return []error{fmt.Errorf("value must be a *StreamBlockValue")}
	}

	if l.Min != -1 && len(data.V) < l.Min {
		errs.AddNonBlockError(fmt.Errorf("Must have at least %d items (has %d)", l.Min, len(data.V))) //lint:ignore ST1005 ignore this lint
		return []error{errs}
	}

	if l.Max != -1 && len(data.V) > l.Max {
		errs.AddNonBlockError(fmt.Errorf("Must have at most %d items (has %d)", l.Max, len(data.V))) //lint:ignore ST1005 ignore this lint
		return []error{errs}
	}

	for _, validator := range l.Validators {
		if err := validator(ctx, value); err != nil {
			return []error{err}
		}
	}

	if fields.IsZero(value) {
		return nil
	}

	for i, v := range value.(*StreamBlockValue).V {
		var child, ok = l.Children.Get(v.Type)
		if !ok {
			continue // this really shouldn't happen
		}

		var e = child.Validate(ctx, v.Data)
		if len(e) != 0 {
			errs.AddError(i, e...)
		}
	}
	if errs.HasErrors() {
		return []error{errs}
	}
	return nil
}

func (l *StreamBlock) RenderForm(ctx context.Context, w io.Writer, id, name string, value interface{}, errors []error, tplCtx ctx.Context) error {
	var (
		ctxData = NewBlockContext(l, tplCtx)
		val     *StreamBlockValue
		ok      bool
	)
	ctxData.ID = id
	ctxData.Name = name
	ctxData.Value = value

	if value == nil || value == "" {
		value = l.GetDefault()
	}

	if value == nil {
		value = newStreamBlockValue(l, []*StreamBlockData{})
	}

	if val, ok = value.(*StreamBlockValue); !ok {
		return fmt.Errorf("value must be a *StreamBlockValue, got %T", value)
	}

	var blockErrs = NewBlockErrors[int](errors...)
	var bt, err = telepath.PackJSON(ctx, JSContext, l)
	if err != nil {
		return err
	}

	return l.RenderTempl(id, name, val, string(bt), blockErrs, ctxData).Render(ctx, w)
}

func (l *StreamBlock) ValueAtPath(bound BoundBlockValue, parts []string) (interface{}, error) {
	if len(parts) == 0 {
		return bound.Data(), nil
	}

	var val, ok = bound.(*StreamBlockValue)
	if !ok {
		return nil, errors.TypeMismatch.Wrapf(
			"[StreamBlock] value must be a *StreamBlockValue, got %T", bound.Data(),
		)
	}

	index, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil, fmt.Errorf("[StreamBlock] invalid index: %s", parts[0])
	}

	if index < 0 || index >= len(val.V) {
		return nil, fmt.Errorf("[StreamBlock] index out of range: %d", index)
	}

	child, ok := l.Children.Get(val.V[index].Type)
	if !ok {
		return nil, errors.FieldNotFound.Wrapf(
			"[StreamBlock] unknown child block type: %s", val.V[index].Type,
		)
	}

	res, err := child.ValueAtPath(
		val.V[index].Data.(BoundBlockValue),
		parts[1:],
	)
	if err != nil {
		err = errors.Wrapf(
			err, "[StreamBlock] index %d", index,
		)
	}
	return res, err
}

func (b *StreamBlock) Render(ctx context.Context, w io.Writer, value interface{}, context ctx.Context) error {
	var blockCtx = NewBlockContext(b, context)
	if b.Template != "" {
		blockCtx.Value = value
		return tpl.FRender(w, blockCtx, b.Template)

	}

	var v, ok = value.(*StreamBlockValue)
	if !ok {
		return fmt.Errorf("value must be a *StreamBlockValue, got %T", value)
	}
	for _, item := range v.V {
		var child, ok = b.Children.Get(item.Type)
		if !ok {
			continue // this can happen after a migration that removed a block type
		}

		if err := child.Render(ctx, w, item.Data, context); err != nil {
			return err
		}
	}
	return nil
}
