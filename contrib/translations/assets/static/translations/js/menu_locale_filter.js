(() => {
    class MenuLocaleFilter {
        constructor(queryParam, selected, options, config = {}) {
            this.queryParam = queryParam;
            this.selected = selected || "";
            this.options = Array.isArray(options) ? options : [];
            this.config = config || {};
            this.inputs = [];
        }

        render(container, onChange) {
            const wrapper = document.createElement("div");
            wrapper.className = "treenodes-menu-filter-item translatable-mixin--locale-selector";
            if (this.config.label) {
                wrapper.setAttribute("role", "radiogroup");
                wrapper.setAttribute("aria-label", this.config.label);
            }

            this.inputs = [];
            for (const opt of this.options) {
                const label = document.createElement("label");
                label.className = "translatable-mixin--locale-selector--locale";
                label.title = opt.label || opt.value;

                //  data-controller="tooltip" data-tooltip-content-value={ strings.ToUpper(t.Language.String()) } data-tooltip-placement-value="bottom" data-tooltip-offset-value="[0, 0]"
                label.dataset.controller = "tooltip";
                label.dataset.tooltipContentValue = opt.value;
                label.dataset.tooltipPlacementValue = "bottom";
                label.dataset.tooltipOffsetValue = "[0, 0]";

                const input = document.createElement("input");
                input.type = "radio";
                input.name = this.queryParam;
                input.value = opt.value;
                input.checked = opt.value === this.selected;

                const icon = document.createElement("span");
                icon.className = "translatable-mixin--locale-selector--icon";
                if (opt.icon) {
                    icon.innerHTML = opt.icon;
                } else {
                    icon.textContent = opt.label || opt.value;
                }

                input.addEventListener("change", () => {
                    if (input.checked) {
                        this.selected = input.value;
                        onChange();
                    }
                });

                label.appendChild(input);
                label.appendChild(icon);
                wrapper.appendChild(label);
                this.inputs.push(input);
            }

            container.appendChild(wrapper);
        }

        getParams() {
            const checked = this.inputs.find((i) => i.checked);
            const value = checked ? checked.value : this.selected;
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
