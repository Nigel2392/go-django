package treenode

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/permissions"
)

type MenuHeader struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type treeMenuItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Numchild int64  `json:"numchild"`
}

type treeMenuResponse struct {
	Header     MenuHeader     `json:"header,omitempty"`
	ParentItem *treeMenuItem  `json:"parent_item,omitempty"`
	Items      []treeMenuItem `json:"items"`
}

type treeModel struct {
	app   *admin.AppDefinition
	model *admin.ModelDefinition
}

func (rt treeModel) treeNodeHandler[T Model](w http.ResponseWriter, r *http.Request, model T) {
	var (
		mainItemID = r.URL.Query().Get(TreeNodeIDVariableName)
		getParent  = r.URL.Query().Get("get_parent")
		response   = &treeMenuResponse{}
		parentItem treeMenuItem
		ctx        = r.Context()
		items      []T
		mainItem   T
		treeNode   *TreeNode[Model]
		prntBool   bool
		err        error
	)

	if !permissions.HasPermission(r, fmt.Sprintf("%s:list", rt.model.GetName())) {
		except.Fail(http.StatusForbidden, nil)
		return
	}

	qs := NewTreeQuerySet(model).WithContext(ctx)
	menuItem := func(node T) treeMenuItem {
		return treeMenuItem{
			ID:       attrs.ToString(attrs.PrimaryKey(ctx, node)),
			Title:    attrs.ToString(node),
			Numchild: node.TreeNodeObject().Numchild,
		}
	}

	if mainItemID == "" {
		items, err = qs.GetNodesByDepth(0, 0, 1000)
		if err != nil {
			except.Fail(http.StatusInternalServerError, err)
			return
		}

		goto renderJSON
	}

	if getParent != "" {
		prntBool, err = strconv.ParseBool(getParent)
		if err != nil {
			except.Fail(http.StatusBadRequest, err)
			return
		}
	}

	mainItem, err = qs.GetNodeByID(mainItemID)
	if err != nil {
		except.Fail(http.StatusNotFound, err)
		return
	}

	treeNode = mainItem.TreeNodeObject()
	if prntBool && !treeNode.IsRoot() {

		// Main item isn't a root node; we can safely fetch the parent node.
		mainItem, err = qs.ParentNode(treeNode.Path, int(treeNode.Depth))
		if err != nil {
			except.Fail(http.StatusInternalServerError, err)
			return
		}

		if !permissions.HasObjectPermission(r, mainItem, fmt.Sprintf("%s:list", rt.model.GetName())) {
			except.Fail(http.StatusForbidden, nil)
			return
		}

	} else if prntBool && treeNode.IsRoot() {
		// Main item is a root node; we can't fetch the parent node.
		// Instead, override items and render the menu JSON.
		items, err = qs.GetNodesByDepth(0, 0, 1000)
		if err != nil {
			except.Fail(http.StatusInternalServerError, err)
			return
		}
		goto renderJSON
	}

	if !permissions.HasObjectPermission(r, mainItem, fmt.Sprintf("%s:list", rt.model.GetName())) {
		except.Fail(http.StatusForbidden, nil)
		return
	}

	// Fetch child nodes of the main item.
	items, err = qs.GetChildNodes(mainItem, 0, 1000)
	if err != nil {
		except.Fail(http.StatusInternalServerError, err)
		return
	}

	parentItem = menuItem(mainItem)
	response.ParentItem = &parentItem

renderJSON:
	response.Items = make([]treeMenuItem, 0, len(items))
	for _, item := range items {
		response.Items = append(response.Items, menuItem(item))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}
