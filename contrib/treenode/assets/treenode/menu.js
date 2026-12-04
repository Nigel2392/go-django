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
        static targets = ["submenu", "template"];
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
