(() => {
    class MenuLocaleFilter {
        constructor(queryParam, selected, options, config = {}) {
            this.queryParam = queryParam;
            this.selected = selected || "";
            this.options = Array.isArray(options) ? options : [];
            this.config = config || {};
            this.select = null;
        }

        render(container, onChange) {
            const wrapper = document.createElement("div");
            wrapper.className = "treenodes-menu-filter-item translatable-menu-filter";

            const select = document.createElement("select");
            select.name = this.queryParam;
            select.className = "translatable-menu-filter--select";
            if (this.config.label) {
                select.setAttribute("aria-label", this.config.label);
            }

            for (const opt of this.options) {
                const optionEl = document.createElement("option");
                optionEl.value = opt.value;
                optionEl.textContent = opt.label || opt.value;
                if (opt.value === this.selected) {
                    optionEl.selected = true;
                }
                select.appendChild(optionEl);
            }

            select.addEventListener("change", () => {
                this.selected = select.value;
                onChange();
            });

            this.select = select;
            wrapper.appendChild(select);
            container.appendChild(wrapper);
        }

        getParams() {
            const value = this.select ? this.select.value : this.selected;
            if (!value) {
                return null;
            }
            return { [this.queryParam]: value };
        }
    }

    if (window.telepath) {
        window.telepath.register("django.translations.MenuLocaleFilter", MenuLocaleFilter);
    }
})();
