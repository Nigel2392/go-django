package filewidget

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"

	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/utils/fileutils"
)

//
//type FileWidgetFile struct {
//	Name    string
//	Bytes   []byte
//	Pos     int
//	CloseFn func() error
//}
//
//func (f *FileWidgetFile) Read(p []byte) (n int, err error) {
//	if f.Pos >= len(f.Bytes) {
//		return 0, io.EOF
//	}
//	n = copy(p, f.Bytes[f.Pos:])
//	f.Pos += n
//	return n, nil
//}
//
//func (f *FileWidgetFile) Seek(offset int64, whence int) (int64, error) {
//	switch whence {
//	case io.SeekStart:
//		f.Pos = int(offset)
//	case io.SeekCurrent:
//		f.Pos += int(offset)
//	case io.SeekEnd:
//		f.Pos = len(f.Bytes) + int(offset)
//	}
//	return int64(f.Pos), nil
//}
//
//func (f *FileWidgetFile) Close() error {
//	if f.CloseFn != nil {
//		return f.CloseFn()
//	}
//	return nil
//}

type FileWidget struct {
	*widgets.BaseWidget
	IsImageField    bool
	DisallowClear   bool
	ForceShowPath   bool
	ForceShowClear  bool
	PathPlaceholder string
	Extensions      []string
	Validators      []func(filename string, file io.Reader) error
}

func NewFileInput(attrs map[string]string, allowedMimeTypes []string, validators ...func(filename string, file io.Reader) error) *FileWidget {
	var base = widgets.NewBaseWidget("file", "forms/widgets/file.html", attrs)
	return &FileWidget{
		BaseWidget: base,
		Validators: validators,
		Extensions: allowedMimeTypes,
	}
}

func NewImageFileInput(attrs map[string]string, allowedMimeTypes []string, validators ...func(filename string, file io.Reader) error) *FileWidget {
	var base = widgets.NewBaseWidget("file", "forms/widgets/image_file.html", attrs)
	return &FileWidget{
		IsImageField: true,
		BaseWidget:   base,
		Validators:   validators,
		Extensions:   allowedMimeTypes,
	}
}

func (f *FileWidget) ValueOmittedFromData(ctx context.Context, data url.Values, files map[string][]filesystem.FileHeader, name string) bool {
	var (
		_, ok1 = files[name]
		_, ok2 = data[fmt.Sprintf("%s__path", name)]
	)

	return !ok1 && !ok2
}

func (b *FileWidget) Media() media.Media {
	var m = media.NewMedia()
	m.AddCSS(media.CSS(django.Static("forms/css/file-input.css")))
	return m
}

func (f *FileWidget) ValueFromDataDict(ctx context.Context, data url.Values, files map[string][]filesystem.FileHeader, name string) (interface{}, []error) {
	var clearVal, ok = data[fmt.Sprintf("%s__clear", name)]
	if ok && len(clearVal) > 0 && (clearVal[0] == "on" || clearVal[0] == "true" || clearVal[0] == "1") {
		return nil, nil
	}

	fileList, hasFile := files[name]
	pathVal, ok := data[fmt.Sprintf("%s__path", name)]
	if ok && !hasFile && len(pathVal) > 0 && pathVal[0] != "" {
		return &widgets.FileObject{
			Name: pathVal[0],
			File: nil,
		}, nil
	}

	if !hasFile {
		return nil, nil
	}

	var fileHeader = fileList[0]
	var file, err = fileHeader.Open()
	if err != nil {
		return nil, []error{err}
	}
	defer file.Close()

	var buf = new(bytes.Buffer)
	if _, err := io.Copy(buf, file); err != nil {
		return nil, []error{err}
	}

	var fileName = filepath.Clean(fileHeader.Name())
	for _, validator := range f.Validators {
		if err := validator(fileName, buf); err != nil {
			return nil, []error{err}
		}
	}

	var fileObj = &widgets.FileObject{
		Name: fileName,
		File: buf,
	}

	return fileObj, nil
}

func (f *FileWidget) ValueToForm(value interface{}) interface{} {
	if value == nil {
		return nil
	}

	switch v := value.(type) {
	case *widgets.FileObject:
		return v.Name
	case mediafiles.StoredObject:
		return v.Path()
	case string:
		return v
	default:
		return nil
	}
}

func (f *FileWidget) Validate(ctx context.Context, value interface{}) []error {
	var errs = f.BaseWidget.Validate(ctx, value)
	if len(errs) > 0 {
		return errs
	}

	if value == nil {
		return nil
	}

	var fileObj, ok = value.(*widgets.FileObject)
	if !ok {
		return append(errs, fmt.Errorf("expected *FileObject, got %T", value))
	}

	if fileObj.File == nil && fileObj.Name == "" {
		return append(errs, fmt.Errorf("file is required"))
	}

	if len(f.Extensions) > 0 && fileObj.Name != "" {
		var ext = filepath.Ext(fileObj.Name)
		if ext == "" {
			return append(errs, fmt.Errorf("file has no extension"))
		}

		var allowed = false
		for _, allowedExt := range f.Extensions {

			if !strings.HasPrefix(allowedExt, ".") {
				allowedExt = "." + allowedExt
			}

			if strings.EqualFold(ext, allowedExt) {
				allowed = true
				break
			}
		}

		if !allowed {
			return append(errs, fmt.Errorf("file extension %s is not allowed", ext))
		}
	}

	for _, validator := range f.Validators {
		if err := validator(fileObj.Name, fileObj.File); err != nil {
			errs = append(errs, err)
		}
	}

	return errs
}

func (f *FileWidget) GetContextData(c context.Context, id, name string, value interface{}, attrs map[string]string) ctx.Context {
	if value != nil && value != f.PathPlaceholder {
		delete(attrs, "required")
	}

	var widgetCtx = f.BaseWidget.GetContextData(c, id, name, value, attrs)
	var data = widgetCtx.Data()
	var widgetAttrs = data["attrs"].(map[string]string)
	var _, required = widgetAttrs["required"]
	if required {
		data["required"] = true
	}

	var extAttr = new(strings.Builder)
	for i, mime := range fileutils.MimeTypesForExtsSeq(f.Extensions) {
		if i > 0 {
			extAttr.WriteString(",")
		}

		if mime == "" {
			extAttr.WriteString(f.Extensions[i])
		} else {
			extAttr.WriteString(mime)
		}
	}

	val := data["value"]
	if val == nil {
		val = f.PathPlaceholder
	}

	data["showPath"] = f.ForceShowPath
	data["showClear"] = f.ForceShowClear
	data["isImage"] = f.IsImageField
	data["disallowClear"] = f.DisallowClear
	data["extensionsAttr"] = extAttr.String()
	data["file_value"] = val
	data["context"] = c
	delete(data, "value")
	return widgetCtx
}

func (f *FileWidget) Render(ctx context.Context, w io.Writer, id string, name string, value interface{}, attrs map[string]string) error {
	return f.RenderWithErrors(ctx, w, id, name, value, nil, attrs, f.GetContextData(ctx, id, name, value, attrs))
}
