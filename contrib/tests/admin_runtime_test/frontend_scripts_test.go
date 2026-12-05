//go:build test

package admin_runtime_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/pages"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/PuerkitoBio/goquery"
)

type jsBundle struct {
	URL  string `json:"url"`
	Code string `json:"code"`
}

type jsInspectionPayload struct {
	HomeURL            string            `json:"home_url"`
	SidebarCookieName  string            `json:"sidebar_cookie_name"`
	PageMenuURL        string            `json:"pagemenu_url"`
	PageMenuQueryParam string            `json:"pagemenu_query_param"`
	PageMenuTemplate   string            `json:"pagemenu_template"`
	RootPageID         int64             `json:"root_page_id"`
	RootPageTitle      string            `json:"root_page_title"`
	ChildPageTitle     string            `json:"child_page_title"`
	Scripts            []jsBundle        `json:"scripts"`
	FetchResponses     map[string]string `json:"fetch_responses"`
	PageControllers    map[string][]string `json:"page_controllers"`
}

type jsInspectionResult struct {
	Errors               []string          `json:"errors"`
	ConsoleErrors        []string          `json:"console_errors"`
	RegisteredControllers []string         `json:"registered_controllers"`
	MissingControllers   map[string][]string `json:"missing_controllers"`
	GlobalsOK            map[string]bool   `json:"globals_ok"`
	PreloadingRemoved    bool              `json:"preloading_removed"`
	SidebarToggledOpen   bool              `json:"sidebar_toggled_open"`
	SidebarCookieAfter   string            `json:"sidebar_cookie_after"`
	SidebarToggledClosed bool              `json:"sidebar_toggled_closed"`
	PageMenuRootCount    int               `json:"pagemenu_root_count"`
	PageMenuRootHasTitle bool              `json:"pagemenu_root_has_title"`
	PageMenuRootHref     string            `json:"pagemenu_root_href"`
	PageMenuChildCount   int               `json:"pagemenu_child_count"`
	PageMenuChildHasTitle bool             `json:"pagemenu_child_has_title"`
	PageMenuClosedClean  bool              `json:"pagemenu_closed_clean"`
}

const frontendJSRunner = `
const fs = require("fs");
const vm = require("vm");

const payload = JSON.parse(fs.readFileSync(0, "utf8"));
const errors = [];
const consoleErrors = [];

class ClassList {
  constructor(el) {
    this._el = el;
    this._set = new Set();
  }
  _syncFromAttr(val) {
    this._set = new Set((val || "").split(/\s+/).filter(Boolean));
  }
  _syncToAttr() {
    this._el._attrs["class"] = Array.from(this._set).join(" ");
  }
  add(...names) { names.forEach(n => n && this._set.add(n)); this._syncToAttr(); }
  remove(...names) { names.forEach(n => this._set.delete(n)); this._syncToAttr(); }
  contains(n) { return this._set.has(n); }
  toggle(n, force) {
    if (force === undefined) {
      if (this._set.has(n)) { this._set.delete(n); this._syncToAttr(); return false; }
      this._set.add(n); this._syncToAttr(); return true;
    }
    if (force) this._set.add(n); else this._set.delete(n);
    this._syncToAttr();
    return !!force;
  }
  toString() { return Array.from(this._set).join(" "); }
}

function toCamel(s) {
  return s.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
}
function toKebab(s) {
  return s.replace(/([A-Z])/g, "-$1").toLowerCase();
}

function makeDataset(el) {
  return new Proxy({}, {
    get(_, prop) {
      if (typeof prop !== "string") return undefined;
      return el.getAttribute("data-" + toKebab(prop));
    },
    set(_, prop, value) {
      if (typeof prop === "string") {
        el.setAttribute("data-" + toKebab(prop), String(value));
      }
      return true;
    },
    deleteProperty(_, prop) {
      if (typeof prop === "string") {
        el.removeAttribute("data-" + toKebab(prop));
      }
      return true;
    }
  });
}

function parseMiniHTML(html, doc) {
  const root = doc.createElement("div");
  const stack = [root];
  const tokenRe = /<!--[\s\S]*?-->|<\/([a-zA-Z0-9_-]+)\s*>|<([a-zA-Z0-9_-]+)([^>]*?)(\/?)>|([^<]+)/g;
  const voidTags = new Set(["area","base","br","col","embed","hr","img","input","link","meta","param","source","track","wbr"]);
  let m;
  while ((m = tokenRe.exec(html)) !== null) {
    const parent = stack[stack.length - 1];
    if (m[1]) {
      if (stack.length > 1) stack.pop();
    } else if (m[2]) {
      const tag = m[2].toLowerCase();
      const el = doc.createElement(tag);
      const attrStr = m[3] || "";
      const attrRe = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g;
      let am;
      while ((am = attrRe.exec(attrStr)) !== null) {
        const val = am[2] !== undefined ? am[2] : (am[3] !== undefined ? am[3] : (am[4] !== undefined ? am[4] : ""));
        el.setAttribute(am[1], val);
      }
      parent.appendChild(el);
      if (!m[4] && !voidTags.has(tag)) {
        stack.push(el);
      }
    } else if (m[5]) {
      const text = m[5];
      if (text.trim() !== "") {
        parent.textContent = (parent.textContent || "") + text;
      }
    }
  }
  return root.children;
}

function matchesSelector(el, sel) {
  if (!el || el.nodeType !== 1) return false;
  sel = sel.trim();
  if (sel.includes(",")) {
    return sel.split(",").some(part => matchesSelector(el, part));
  }
  const tokens = sel.split(/\s+/);
  if (tokens.length > 1) {
    if (!matchesSimple(el, tokens[tokens.length - 1])) return false;
    let cur = el.parentElement;
    let idx = tokens.length - 2;
    while (cur && idx >= 0) {
      if (matchesSimple(cur, tokens[idx])) idx--;
      cur = cur.parentElement;
    }
    return idx < 0;
  }
  return matchesSimple(el, sel);
}

function matchesSimple(el, sel) {
  let rem = sel;
  const tagMatch = rem.match(/^([a-zA-Z0-9_-]+)/);
  if (tagMatch) {
    if (el.tagName.toLowerCase() !== tagMatch[1].toLowerCase()) return false;
    rem = rem.slice(tagMatch[1].length);
  }
  const partRe = /(#([a-zA-Z0-9_-]+))|(\.([a-zA-Z0-9_-]+))|(\[([a-zA-Z0-9_:-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\])/g;
  let pm;
  while ((pm = partRe.exec(rem)) !== null) {
    if (pm[2]) {
      if (el.getAttribute("id") !== pm[2]) return false;
    } else if (pm[4]) {
      if (!el.classList.contains(pm[4])) return false;
    } else if (pm[6]) {
      const attrVal = el.getAttribute(pm[6]);
      if (attrVal === null) return false;
      const expected = pm[7] !== undefined ? pm[7] : (pm[8] !== undefined ? pm[8] : pm[9]);
      if (expected !== undefined && attrVal !== expected) return false;
    }
  }
  return true;
}

class MiniNode {
  constructor(nodeType, tagName, ownerDocument) {
    this.nodeType = nodeType;
    this.tagName = (tagName || "").toUpperCase();
    this.nodeName = this.tagName;
    this.ownerDocument = ownerDocument;
    this._attrs = {};
    this.children = [];
    this.childNodes = this.children;
    this.parentNode = null;
    this.parentElement = null;
    this.style = {};
    this._listeners = {};
    this._textContent = "";
    this._innerHTML = "";
    this.classList = new ClassList(this);
    this.dataset = makeDataset(this);
    this.offsetHeight = 20;
  }
  get firstElementChild() { return this.children[0] || null; }
  get firstChild() { return this.children[0] || null; }
  get id() { return this.getAttribute("id") || ""; }
  set id(v) { this.setAttribute("id", String(v)); }
  get className() { return this.getAttribute("class") || ""; }
  set className(v) { this.setAttribute("class", String(v)); }
  get textContent() {
    if (this.children.length === 0) return this._textContent;
    return this._textContent + this.children.map(c => c.textContent).join("");
  }
  set textContent(v) {
    this._textContent = String(v);
    if (v === "") this.children = this.childNodes = [];
  }
  get innerHTML() {
    if (this._innerHTML) return this._innerHTML;
    return this.children.map(c => c.outerHTML).join("");
  }
  set innerHTML(html) {
    this.children = this.childNodes = [];
    this._textContent = "";
    this._innerHTML = String(html);
    if (html && this.tagName !== "TEMPLATE") {
      const parsed = parseMiniHTML(String(html), this.ownerDocument);
      for (const c of parsed) this.appendChild(c);
      this._innerHTML = "";
    }
  }
  get outerHTML() {
    const attrs = Object.entries(this._attrs).map(([k, v]) => " " + k + '="' + String(v) + '"').join("");
    return "<" + this.tagName.toLowerCase() + attrs + ">" + this.innerHTML + "</" + this.tagName.toLowerCase() + ">";
  }
  getAttribute(k) {
    return Object.prototype.hasOwnProperty.call(this._attrs, k) ? this._attrs[k] : null;
  }
  setAttribute(k, v) {
    this._attrs[k] = String(v);
    if (k === "class") this.classList._syncFromAttr(String(v));
  }
  removeAttribute(k) {
    delete this._attrs[k];
    if (k === "class") this.classList._syncFromAttr("");
  }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this._attrs, k); }
  get attributes() {
    return Object.entries(this._attrs).map(([name, value]) => ({ name, value }));
  }
  appendChild(child) {
    if (!child) return child;
    child.parentNode = this;
    child.parentElement = this;
    this.children.push(child);
    return child;
  }
  removeChild(child) {
    const i = this.children.indexOf(child);
    if (i >= 0) this.children.splice(i, 1);
    child.parentNode = null;
    child.parentElement = null;
    return child;
  }
  remove() {
    if (this.parentNode) this.parentNode.removeChild(this);
  }
  contains(node) {
    if (node === this) return true;
    for (const c of this.children) {
      if (c.contains(node)) return true;
    }
    return false;
  }
  matches(sel) { return matchesSelector(this, sel); }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (matchesSelector(cur, sel)) return cur;
      cur = cur.parentElement;
    }
    return null;
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => {
      for (const c of n.children) {
        if (matchesSelector(c, sel)) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  getElementsByTagName(tag) {
    const t = tag.toUpperCase();
    const out = [];
    const walk = (n) => {
      for (const c of n.children) {
        if (t === "*" || c.tagName === t) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }
  addEventListener(type, fn) {
    if (!this._listeners[type]) this._listeners[type] = [];
    this._listeners[type].push(fn);
  }
  removeEventListener(type, fn) {
    if (!this._listeners[type]) return;
    this._listeners[type] = this._listeners[type].filter(f => f !== fn);
  }
  dispatchEvent(ev) {
    const list = this._listeners[ev.type] || [];
    for (const fn of list) fn.call(this, ev);
    return true;
  }
  animate() {
    const anim = { onfinish: null };
    setTimeout(() => { if (anim.onfinish) anim.onfinish(); }, 0);
    return anim;
  }
  getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }; }
}

class MiniEvent {
  constructor(type, init) {
    this.type = type;
    this.bubbles = !!(init && init.bubbles);
    this.cancelable = !!(init && init.cancelable);
    this.detail = init ? init.detail : undefined;
    this.defaultPrevented = false;
  }
  preventDefault() { this.defaultPrevented = true; }
  stopPropagation() {}
}

let cookieJar = {};
const doc = new MiniNode(9, "#document", null);
doc.ownerDocument = doc;
doc.documentElement = new MiniNode(1, "html", doc);
doc.head = new MiniNode(1, "head", doc);
doc.body = new MiniNode(1, "body", doc);
doc.body.classList.add("preloading");
doc.documentElement.appendChild(doc.head);
doc.documentElement.appendChild(doc.body);
doc.children = doc.childNodes = [doc.documentElement];
doc.readyState = "complete";
doc.createElement = (tag) => new MiniNode(1, tag, doc);
doc.createTextNode = (t) => { const n = new MiniNode(3, "#text", doc); n._textContent = String(t); return n; };
doc.createDocumentFragment = () => new MiniNode(11, "#document-fragment", doc);
doc.createTreeWalker = (root) => {
  const flat = [];
  const walk = (n) => { flat.push(n); for (const c of n.children) walk(c); };
  if (root) walk(root);
  let i = 0;
  return {
    currentNode: flat[0] || null,
    nextNode() {
      i++;
      this.currentNode = flat[i] || null;
      return this.currentNode;
    }
  };
};
doc.getElementById = (id) => doc.querySelector("#" + id);
Object.defineProperty(doc, "cookie", {
  get() {
    return Object.entries(cookieJar).map(([k, v]) => k + "=" + v).join("; ");
  },
  set(str) {
    const first = String(str).split(";")[0];
    const eq = first.indexOf("=");
    if (eq > 0) {
      cookieJar[first.slice(0, eq).trim()] = first.slice(eq + 1).trim();
    }
  }
});

class MockMutationObserver {
  constructor(cb) { this.cb = cb; }
  observe() {}
  disconnect() {}
  takeRecords() { return []; }
}

const storage = new Map();
const mockStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
  clear: () => storage.clear()
};

const win = {
  document: doc,
  console: {
    log: () => {},
    info: () => {},
    debug: () => {},
    warn: () => {},
    error: (...args) => {
      consoleErrors.push(args.map(a => (a instanceof Error ? a.message : String(a))).join(" "));
    }
  },
  Element: MiniNode,
  HTMLElement: MiniNode,
  HTMLTemplateElement: MiniNode,
  Node: Object.assign(MiniNode, { ELEMENT_NODE: 1, TEXT_NODE: 3, DOCUMENT_NODE: 9, DOCUMENT_FRAGMENT_NODE: 11 }),
  NodeFilter: { SHOW_ELEMENT: 1, SHOW_ALL: 0xFFFFFFFF },
  MutationObserver: MockMutationObserver,
  Event: MiniEvent,
  CustomEvent: MiniEvent,
  URL,
  URLSearchParams,
  location: { href: "http://127.0.0.1" + payload.home_url, pathname: payload.home_url, origin: "http://127.0.0.1", search: "" },
  navigator: { userAgent: "AdminRuntimeTest/1.0", language: "en-US" },
  localStorage: mockStorage,
  sessionStorage: mockStorage,
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  matchMedia: () => ({ matches: false, addListener: () => {}, removeListener: () => {}, addEventListener: () => {} }),
  requestAnimationFrame: (fn) => setTimeout(fn, 0),
  cancelAnimationFrame: (id) => clearTimeout(id),
  setTimeout,
  clearTimeout,
  setInterval,
  clearInterval,
  addEventListener: (t, fn) => doc.addEventListener(t, fn),
  removeEventListener: (t, fn) => doc.removeEventListener(t, fn),
  dispatchEvent: (ev) => doc.dispatchEvent(ev),
  fetch: async (urlStr) => {
    const key = String(urlStr);
    const body = payload.fetch_responses[key];
    if (body === undefined) {
      throw new Error("unexpected fetch URL: " + key);
    }
    return {
      ok: true,
      status: 200,
      text: async () => body,
      json: async () => JSON.parse(body)
    };
  }
};
win.window = win;
win.self = win;
win.globalThis = win;

const ctx = vm.createContext(win);

process.on("unhandledRejection", (err) => {
  errors.push("unhandledRejection: " + (err && err.stack ? err.stack : String(err)));
});

(async () => {
  for (const script of payload.scripts) {
    try {
      vm.runInContext(script.code, ctx, { filename: script.url });
    } catch (e) {
      errors.push("script " + script.url + ": " + (e && e.stack ? e.stack : String(e)));
    }
  }

  // Trigger DOMContentLoaded and let the 100ms preloading timer fire.
  doc.dispatchEvent(new MiniEvent("DOMContentLoaded"));
  await new Promise(r => setTimeout(r, 150));

  const preloadingRemoved = !doc.body.classList.contains("preloading");

  const globalsOK = {
    AdminSite: !!win.AdminSite,
    Stimulus: !!win.Stimulus,
    StimulusController: typeof win.StimulusController === "function",
    telepath: !!win.telepath,
    i18n_gettext: !!(win.i18n && typeof win.i18n.gettext === "function"),
    i18n_ngettext: !!(win.i18n && typeof win.i18n.ngettext === "function"),
    getCookie: typeof win.getCookie === "function",
    setCookie: typeof win.setCookie === "function",
    sprintf: typeof win.sprintf === "function"
  };

  // Extract registered Stimulus controller constructors from router.modulesByIdentifier.
  const registeredMap = new Map();
  if (win.Stimulus && win.Stimulus.router && win.Stimulus.router.modulesByIdentifier) {
    for (const [id, mod] of win.Stimulus.router.modulesByIdentifier.entries()) {
      registeredMap.set(id, mod.definition.controllerConstructor);
    }
  }
  const registeredControllers = Array.from(registeredMap.keys()).sort();

  // Check every data-controller referenced in rendered HTML pages.
  const missingControllers = {};
  for (const [pageURL, ctrls] of Object.entries(payload.page_controllers)) {
    const missing = ctrls.filter(c => !registeredMap.has(c));
    if (missing.length > 0) {
      missingControllers[pageURL] = missing;
    }
  }

  // Exercise real SidebarController.
  let sidebarToggledOpen = false;
  let sidebarCookieAfter = "";
  let sidebarToggledClosed = false;
  const SidebarCtor = registeredMap.get("sidebar");
  if (SidebarCtor) {
    try {
      const sidebarEl = doc.createElement("div");
      sidebarEl.id = "sidebar";
      sidebarEl.classList.add("collapsed");
      sidebarEl.setAttribute("data-controller", "sidebar");
      sidebarEl.setAttribute("data-sidebar-cookie-name-value", payload.sidebar_cookie_name);
      doc.body.appendChild(sidebarEl);

      const ctrl = Object.create(SidebarCtor.prototype);
      ctrl.context = { element: sidebarEl, application: win.Stimulus, identifier: "sidebar" };
      Object.defineProperty(ctrl, "element", { get: () => sidebarEl });
      Object.defineProperty(ctrl, "cookieNameValue", { get: () => payload.sidebar_cookie_name });
      ctrl.connect();
      ctrl.toggle(new MiniEvent("click"));
      sidebarToggledOpen = !sidebarEl.classList.contains("collapsed");
      sidebarCookieAfter = win.getCookie(payload.sidebar_cookie_name) || "";
      ctrl.toggle(new MiniEvent("click"));
      sidebarToggledClosed = sidebarEl.classList.contains("collapsed");
    } catch (e) {
      errors.push("SidebarController: " + (e && e.stack ? e.stack : String(e)));
    }
  } else {
    errors.push("SidebarController not registered in Stimulus");
  }

  // Exercise real PageMenuController against real /admin/pages/api/menu JSON responses.
  let pageMenuRootCount = 0;
  let pageMenuRootHasTitle = false;
  let pageMenuRootHref = "";
  let pageMenuChildCount = 0;
  let pageMenuChildHasTitle = false;
  let pageMenuClosedClean = false;
  const PageMenuCtor = registeredMap.get("pagemenu");
  if (PageMenuCtor) {
    try {
      const wrap = doc.createElement("div");
      wrap.setAttribute("data-controller", "pagemenu");
      const submenu = doc.createElement("div");
      submenu.classList.add("pages-submenu-menu");
      const tpl = doc.createElement("template");
      tpl.innerHTML = payload.pagemenu_template;
      wrap.appendChild(submenu);
      wrap.appendChild(tpl);
      doc.body.appendChild(wrap);

      const ctrl = Object.create(PageMenuCtor.prototype);
      ctrl.context = { element: wrap, application: win.Stimulus, identifier: "pagemenu" };
      Object.defineProperty(ctrl, "element", { get: () => wrap });
      Object.defineProperty(ctrl, "submenuTarget", { get: () => submenu });
      Object.defineProperty(ctrl, "templateTarget", { get: () => tpl });
      Object.defineProperty(ctrl, "urlValue", { get: () => payload.pagemenu_url });
      Object.defineProperty(ctrl, "urlqueryValue", { get: () => payload.pagemenu_query_param });

      ctrl.connect();
      ctrl.toggle();
      await new Promise(r => setTimeout(r, 30));

      const rootItems = submenu.querySelectorAll(".menu-item");
      pageMenuRootCount = rootItems.length;
      pageMenuRootHasTitle = submenu.textContent.includes(payload.root_page_title);
      const firstLink = submenu.querySelector("a.menu-item-link");
      pageMenuRootHref = firstLink ? (firstLink.getAttribute("href") || "") : "";

      // Drill down into root page's children via levelDown.
      const btnDown = doc.createElement("button");
      btnDown.dataset.pageId = String(payload.root_page_id);
      ctrl.levelDown({ currentTarget: btnDown });
      await new Promise(r => setTimeout(r, 30));

      const childItems = submenu.querySelectorAll(".menu-item");
      pageMenuChildCount = childItems.length;
      pageMenuChildHasTitle = submenu.textContent.includes(payload.child_page_title);

      // Toggle closed and verify cleanup.
      ctrl.toggle();
      pageMenuClosedClean = !wrap.classList.contains("open") && submenu.children.length === 0;
    } catch (e) {
      errors.push("PageMenuController: " + (e && e.stack ? e.stack : String(e)));
    }
  } else {
    errors.push("PageMenuController not registered in Stimulus");
  }

  const out = {
    errors,
    console_errors: consoleErrors,
    registered_controllers: registeredControllers,
    missing_controllers: missingControllers,
    globals_ok: globalsOK,
    preloading_removed: preloadingRemoved,
    sidebar_toggled_open: sidebarToggledOpen,
    sidebar_cookie_after: sidebarCookieAfter,
    sidebar_toggled_closed: sidebarToggledClosed,
    pagemenu_root_count: pageMenuRootCount,
    pagemenu_root_has_title: pageMenuRootHasTitle,
    pagemenu_root_href: pageMenuRootHref,
    pagemenu_child_count: pageMenuChildCount,
    pagemenu_child_has_title: pageMenuChildHasTitle,
    pagemenu_closed_clean: pageMenuClosedClean
  };
  process.stdout.write(JSON.stringify(out));
})();
`

func collectControllersFromDoc(doc *goquery.Document) []string {
	seen := make(map[string]bool)
	var out []string
	doc.Find("[data-controller]").Each(func(_ int, s *goquery.Selection) {
		raw, _ := s.Attr("data-controller")
		for _, tok := range strings.Fields(raw) {
			if !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
	})
	return out
}

func TestFrontendJSExecutionAndStimulusControllers(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node not found in PATH: %v", err)
	}

	// Ensure a root + child page exist for live PageMenuController verification.
	roots, err := pages.NewPageQuerySet().RootPages().AllNodes()
	if err != nil {
		t.Fatalf("query root pages: %v", err)
	}
	var rootNode, childNode *pages.PageNode
	if len(roots) == 0 {
		ct := contenttypes.NewContentType(&TestArticlePage{})
		rr := doRequest(t, http.MethodPost, admin.AdminSite.Reverse("pages:root_add", ct.AppLabel(), ct.Model()), url.Values{
			"Title":   {"JS Menu Root"},
			"Slug":    {"js-menu-root"},
			"Summary": {"Root for JS test"},
		}, true)
		if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound {
			t.Fatalf("create root page for JS test: status %d", rr.Code)
		}
		roots, err = pages.NewPageQuerySet().RootPages().AllNodes()
		if err != nil || len(roots) == 0 {
			t.Fatalf("reload root page for JS test: len=%d err=%v", len(roots), err)
		}
	}
	rootNode = roots[0]

	children, err := pages.NewPageQuerySet().GetChildNodes(rootNode, pages.StatusFlagNone, 0, 50)
	if err != nil {
		t.Fatalf("query child pages: %v", err)
	}
	if len(children) == 0 {
		ct := contenttypes.NewContentType(&TestArticlePage{})
		rr := doRequest(t, http.MethodPost, admin.AdminSite.Reverse("pages:add", rootNode.ID(), ct.AppLabel(), ct.Model()), url.Values{
			"Title":   {"JS Menu Child"},
			"Slug":    {"js-menu-child"},
			"Summary": {"Child for JS test"},
		}, true)
		if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound {
			t.Fatalf("create child page for JS test: status %d", rr.Code)
		}
		children, err = pages.NewPageQuerySet().GetChildNodes(rootNode, pages.StatusFlagNone, 0, 50)
		if err != nil || len(children) == 0 {
			t.Fatalf("reload child page for JS test: len=%d err=%v", len(children), err)
		}
	}
	childNode = children[0]

	// Render key admin pages and collect their scripts & data-controller attributes.
	homeURL := admin.AdminSite.Reverse("home")
	_, homeDoc := getHTML(t, homeURL)

	sidebarCookie, _ := homeDoc.Find("#sidebar").Attr("data-sidebar-cookie-name-value")
	pagemenuEl := homeDoc.Find("[data-controller='pagemenu']")
	pagemenuURL, _ := pagemenuEl.Attr("data-pagemenu-url-value")
	pagemenuQuery, _ := pagemenuEl.Attr("data-pagemenu-urlquery-value")
	pagemenuTpl, err := pagemenuEl.Find("template[data-pagemenu-target='template']").Html()
	if err != nil || strings.TrimSpace(pagemenuTpl) == "" {
		t.Fatalf("failed to extract pagemenu <template> from home HTML: err=%v", err)
	}

	pagesToInspect := []string{
		homeURL,
		admin.AdminSite.Reverse("search"),
		admin.AdminSite.Reverse("auth:user"),
		admin.AdminSite.Reverse("auth:user:edit", testAdminUsr.ID),
		admin.AdminSite.Reverse("documents:document"),
		admin.AdminSite.Reverse("images:image"),
		admin.AdminSite.Reverse("pages"),
		admin.AdminSite.Reverse("pages:edit", childNode.ID()),
		admin.AdminSite.Reverse("settings:site"),
		admin.AdminSite.Reverse("shop"),
		admin.AdminSite.Reverse("shop:coupons:add"),
	}

	pageControllers := make(map[string][]string, len(pagesToInspect))
	seenScripts := make(map[string]bool)
	var scripts []jsBundle

	for _, pageURL := range pagesToInspect {
		_, doc := getHTML(t, pageURL)
		pageControllers[pageURL] = collectControllersFromDoc(doc)
		doc.Find("script[src]").Each(func(_ int, s *goquery.Selection) {
			src, ok := s.Attr("src")
			if !ok || src == "" || seenScripts[src] {
				return
			}
			seenScripts[src] = true
			rr := doRequest(t, http.MethodGet, src, nil, true)
			if rr.Code != http.StatusOK {
				t.Errorf("JS bundle %q on %s returned HTTP %d", src, pageURL, rr.Code)
				return
			}
			scripts = append(scripts, jsBundle{
				URL:  src,
				Code: rr.Body.String(),
			})
		})
	}

	// Capture real /api/menu JSON responses for root and child navigation.
	rootMenuReqURL := fmt.Sprintf("%s?%s=", pagemenuURL, pagemenuQuery)
	childMenuReqURL := fmt.Sprintf("%s?%s=%d", pagemenuURL, pagemenuQuery, rootNode.ID())
	fetchResponses := make(map[string]string)
	for _, apiURL := range []string{rootMenuReqURL, childMenuReqURL} {
		rr := doRequest(t, http.MethodGet, apiURL, nil, true)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s returned HTTP %d", apiURL, rr.Code)
		}
		fetchResponses[apiURL] = rr.Body.String()
	}

	payload := jsInspectionPayload{
		HomeURL:            homeURL,
		SidebarCookieName:  sidebarCookie,
		PageMenuURL:        pagemenuURL,
		PageMenuQueryParam: pagemenuQuery,
		PageMenuTemplate:   pagemenuTpl,
		RootPageID:         rootNode.ID(),
		RootPageTitle:      rootNode.Title,
		ChildPageTitle:     childNode.Title,
		Scripts:            scripts,
		FetchResponses:     fetchResponses,
		PageControllers:    pageControllers,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal JS inspection payload: %v", err)
	}

	cmd := exec.Command(nodeBin, "-e", frontendJSRunner)
	cmd.Stdin = bytes.NewReader(payloadBytes)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node JS verification failed: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
	}

	var res jsInspectionResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal JS verification output: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}

	if len(res.Errors) > 0 {
		t.Errorf("uncaught JS execution errors: %v", res.Errors)
	}
	if len(res.ConsoleErrors) > 0 {
		t.Errorf("console.error emitted during JS execution: %v", res.ConsoleErrors)
	}
	for name, ok := range res.GlobalsOK {
		if !ok {
			t.Errorf("expected JS global %q to be initialized", name)
		}
	}
	if len(res.MissingControllers) > 0 {
		t.Errorf("HTML references unregistered Stimulus controllers: %v (registered=%v)", res.MissingControllers, res.RegisteredControllers)
	}
	if !res.PreloadingRemoved {
		t.Errorf("expected DOMContentLoaded handler to remove body.preloading class")
	}
	if !res.SidebarToggledOpen || res.SidebarCookieAfter != "true" || !res.SidebarToggledClosed {
		t.Errorf("SidebarController toggle failed: open=%v cookie=%q closed=%v", res.SidebarToggledOpen, res.SidebarCookieAfter, res.SidebarToggledClosed)
	}
	if res.PageMenuRootCount == 0 || !res.PageMenuRootHasTitle {
		t.Errorf("PageMenuController root fetch/render failed: count=%d hasTitle=%v", res.PageMenuRootCount, res.PageMenuRootHasTitle)
	}
	expectedRootHref := admin.AdminSite.Reverse("pages:list", rootNode.ID())
	if res.PageMenuRootHref != expectedRootHref {
		t.Errorf("PageMenuController rendered root link href=%q, want %q", res.PageMenuRootHref, expectedRootHref)
	}
	if res.PageMenuChildCount < 2 || !res.PageMenuChildHasTitle {
		t.Errorf("PageMenuController levelDown child fetch/render failed: count=%d hasTitle=%v", res.PageMenuChildCount, res.PageMenuChildHasTitle)
	}
	if !res.PageMenuClosedClean {
		t.Errorf("PageMenuController close did not clean up .open / submenu children")
	}

	t.Logf("Verified %d JS bundles and %d Stimulus controllers (%v) across %d admin pages with 0 console/runtime errors",
		len(scripts), len(res.RegisteredControllers), res.RegisteredControllers, len(pagesToInspect))
}
