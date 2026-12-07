(() => {
    function buildTemplate(template, node) {
        const item = template.content.firstElementChild.cloneNode(true);
        item.id = "treenode-" + node.id;
        item.querySelector(".menu-item-label").textContent = node.title;
        const link = item.querySelector("a");
        link.setAttribute("href", link.getAttribute("href").replace("__NODE_ID__", encodeURIComponent(node.id)));
        for (const button of item.querySelectorAll("[data-treenode-id]")) {
            button.dataset.treenodeId = node.id;
        }
        return item;
    }

    class TreeMenuController extends window.StimulusController {
        static targets = ["submenu", "template", "filters", "rootLink"];
        static values = { url: String, urlquery: String };

        connect() {
            this.element.menuController = this;
            this.element.dataset.menuController = "true";
            this.onMenuOpen = (event) => {
                if (event.detail.action === "open" && event.detail.menu !== this) {
                    if (!this.element.contains(event.detail.menu.element) && !event.detail.menu.element.contains(this.element)) {
                        this.close();
                    }
                }
            };
            document.addEventListener("menu:open", this.onMenuOpen);
        }

        disconnect() {
            document.removeEventListener("menu:open", this.onMenuOpen);
            this.request?.abort();
        }

        toggle() {
            if (this.element.classList.contains("open")) {
                this.close();
            } else {
                this.open();
            }
        }

        levelUp(event) {
            this.fetchItems(event.currentTarget.dataset.treenodeId, { get_parent: "true" });
        }

        levelDown(event) {
            this.fetchItems(event.currentTarget.dataset.treenodeId);
        }

        filterChange() {
            this.syncRootLink();
            if (this.element.classList.contains("open")) {
                this.fetchItems();
            }
        }

        filterSubmit(event) {
            event.preventDefault();
            this.filterChange();
        }

        filterParams() {
            if (!this.hasFiltersTarget) {
                return null;
            }
            if (this.filtersTarget.menuFiltersController) {
                return this.filtersTarget.menuFiltersController.getParams();
            }
            if (this.filtersTarget instanceof HTMLFormElement) {
                const params = new URLSearchParams();
                for (const [k, v] of new FormData(this.filtersTarget).entries()) {
                    if (typeof v === "string" && v !== "") {
                        params.append(k, v);
                    }
                }
                return params;
            }
            return null;
        }

        syncRootLink() {
            if (!this.hasRootLinkTarget) {
                return;
            }
            if (!this.baseRootURL) {
                this.baseRootURL = this.rootLinkTarget.getAttribute("href") || "";
            }
            const params = this.filterParams();
            if (!params || Array.from(params.keys()).length === 0) {
                this.rootLinkTarget.setAttribute("href", this.baseRootURL);
                return;
            }
            const [basePath, existingQuery] = this.baseRootURL.split("?", 2);
            const merged = new URLSearchParams(existingQuery || "");
            for (const [k, v] of params.entries()) {
                merged.set(k, v);
            }
            this.rootLinkTarget.setAttribute("href", basePath + "?" + merged.toString());
        }

        open() {
            this.element.classList.add("open");
            this.element.setAttribute("aria-expanded", "true");
            document.dispatchEvent(new CustomEvent("menu:open", {
                detail: { action: "open", menu: this },
            }));
            this.fetchItems();
        }

        close() {
            this.request?.abort();
            this.element.classList.remove("open");
            this.element.setAttribute("aria-expanded", "false");
            this.submenuTarget.replaceChildren();
        }

        async fetchItems(nodeId = "", params = {}) {
            this.request?.abort();
            const request = new AbortController();
            this.request = request;
            const query = new URLSearchParams(params);
            const filterParams = this.filterParams();
            if (filterParams) {
                for (const [k, v] of filterParams.entries()) {
                    if (!query.has(k)) {
                        query.append(k, v);
                    }
                }
            }
            this.syncRootLink();
            query.set(this.urlqueryValue, nodeId);
            this.submenuTarget.textContent = "Loading...";

            try {
                const response = await fetch(this.urlValue + "?" + query, { signal: request.signal });
                if (!response.ok) {
                    throw new Error("Menu request returned " + response.status);
                }
                const data = await response.json();
                if (!request.signal.aborted) {
                    this.submenuTarget.replaceChildren();
                    this.render(data);
                }
            } catch (error) {
                if (!request.signal.aborted) {
                    console.error("Error fetching menu items", error);
                    this.submenuTarget.textContent = "Error fetching menu items";
                }
            }
        }

        render(data) {
            if (data.parent_item) {
                const item = buildTemplate(this.templateTarget, data.parent_item);
                item.classList.add("header-menu-item");
                item.querySelector(".level-down").remove();
                this.submenuTarget.appendChild(item);
            }

            for (const node of data.items) {
                const item = buildTemplate(this.templateTarget, node);
                item.querySelector(".level-up").remove();
                if (node.numchild <= 0) {
                    item.querySelector(".level-down").remove();
                }
                this.submenuTarget.appendChild(item);
            }
        }
    }

    window.Stimulus.register("treemenu", TreeMenuController);
})();
