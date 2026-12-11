(() => {
    class MenuFilter {
        constructor(html) {
            this.html = html;
        }

        render(container, onChange) {
            const wrapper = document.createElement("div");
            wrapper.className = "treenodes-menu-filter-item";
            wrapper.innerHTML = this.html;
            wrapper.addEventListener("change", () => onChange());
            container.appendChild(wrapper);
        }
    }

    class TreeMenuFiltersController extends window.StimulusController {
        static values = { filters: String };

        connect() {
            this.element.menuFiltersController = this;
            this.instances = [];

            if (!this.hasFiltersValue || !this.filtersValue || !window.telepath) {
                return;
            }

            let packed;
            try {
                packed = JSON.parse(this.filtersValue);
            } catch (err) {
                console.error("[TreeMenuFiltersController] failed to parse filters JSON:", err);
                return;
            }

            let unpacked;
            try {
                unpacked = window.telepath.unpack(packed);
            } catch (err) {
                console.error("[TreeMenuFiltersController] failed to unpack telepath filters:", err);
                return;
            }

            this.instances = Array.isArray(unpacked) ? unpacked : [unpacked];
            this.element.replaceChildren();

            const notify = () => {
                this.dispatch("change", {
                    detail: { params: this.getParams() },
                });
            };

            for (const filter of this.instances) {
                if (filter && typeof filter.render === "function") {
                    filter.render(this.element, notify);
                }
            }
        }

        getParams() {
            const params = new URLSearchParams();
            if (this.element instanceof HTMLFormElement) {
                const formData = new FormData(this.element);
                for (const [key, value] of formData.entries()) {
                    if (typeof value === "string" && value !== "") {
                        params.append(key, value);
                    }
                }
            }

            for (const filter of this.instances) {
                if (filter && typeof filter.getParams === "function") {
                    const extra = filter.getParams();
                    if (!extra) {
                        continue;
                    }
                    const entries = extra instanceof URLSearchParams
                        ? extra.entries()
                        : Object.entries(extra);
                    for (const [key, value] of entries) {
                        if (value !== undefined && value !== null && value !== "") {
                            params.set(key, String(value));
                        }
                    }
                }
            }

            return params;
        }
    }

    if (window.telepath) {
        window.telepath.register("django.treenode.MenuFilter", MenuFilter);
    }
    window.Stimulus.register("treemenu-filters", TreeMenuFiltersController);
})();
