import { BoundBlock, Block, BlockMeta } from '../base';
import { BoundWidget, Widget } from '../../widgets/widget';
import { jsx } from '../../../../../admin/static_src/jsx';
import { PanelComponent } from '../../../../../panels.static_src/utils/panels';
import { copyAttrs, slugify } from '../utils';

class BoundFieldBlock extends BoundBlock<FieldBlock> {
    errorList: HTMLElement;
    labelWrapper: HTMLElement;
    helpText: HTMLElement;
    inputWrapper: HTMLElement;
    widget: BoundWidget;
    attrs: any;

    constructor(block: FieldBlock, placeholder: HTMLElement, name: string, id: string, initialState: any, initialError: any, attrs: any = {}) {

        const errorList = (
           <ul class="field-errors"></ul>
        )

        const labelWrapper = (
           <div class="field-label">
               <label for={id}>{block.meta.label}</label>
           </div>
        )

        const inputWrapper = block.newInputWrapper();

        const root = PanelComponent({
            panelId: `panel-${slugify(name)}`,
            class: "field-block",
            allowPanelLink: !!block.meta.label,
            heading: labelWrapper,
            helpText: block.meta.helpText ? (
                <div class="field-help">{block.meta.helpText}</div>
            ) : null,
            errors: errorList,
            children: inputWrapper,
        });

        copyAttrs(
            placeholder,
            root.hasAttribute.bind(root),
            root.body.setAttribute.bind(root.body),
        );

        placeholder.replaceWith(root);

        super(block, name, root);
        this.inputWrapper = inputWrapper;
        this.errorList = errorList;
        this.labelWrapper = labelWrapper;
        this.attrs = attrs;
        
        const options = {
            attributes: this.getAttributes(),
        };

        initialState = initialState ?? block.meta.default ?? null;

        this.widget = block.widget.render(
           this.inputWrapper, name, id, initialState, options,
        );

        if (initialError) {
           this.setError(initialError);
        }
    }

    getAttributes(): any {
        const attrs = this.attrs || {};

        if (this.block.meta.required) {
            attrs['required'] = 'required';
        }

        if (this.block.meta.readonly) {
            attrs['disabled'] = 'disabled';
        }

        return attrs;
    }

    getLabel(): string {
        return this.widget.getTextLabel();
    }

    getState(): any {
        return this.widget.getState();
    }

    setState(state: any): void {
        console.log("state", state);
        this.widget.setState(state);
    }

    getValue(): any {
        return this.widget.getValue();
    }

    setValue(value: any): void {
        this.widget.setValue(value);
    }

    setError(errors: any): void {
        if (!errors || errors?.length === 0) {
            return;
        }

        if (Array.isArray(errors)) {
            
            if (!errors.length) {
                this.errorList.innerHTML = "";
                return;
            }
            
            this.errorList.innerHTML = "";
            errors.forEach((error: string) => {
                const errorItem = (
                    <li>{error}</li>
                );
                this.errorList.appendChild(errorItem);
            });
        } else if (typeof errors === 'object') {
            var keys = Object.keys(errors);
            this.errorList.innerHTML = "";
            if (!keys.length) {
                return;
            }
            
            keys.forEach((key: string) => {
                errors[key].forEach((error: string) => {
                    const errorItem = (
                        <li>{error}</li>
                    );
                    this.errorList.appendChild(errorItem);
                });
            })
        } else {
            this.errorList.innerHTML = "";
            this.errorList.appendChild(
                <li>{errors}</li>
            );
        }
    }
}

class FieldBlock extends Block {
    name: string;
    widget: Widget;
    blockClass: any;

    constructor(name: string, widget: Widget, meta: BlockMeta) {
        super();
        this.name = name;
        this.widget = widget;
        this.meta = meta;
        this.blockClass = BoundFieldBlock;
    }

    newInputWrapper() {
        return (
            <div class="field-widget"></div>
        )
    }
    
    render(root: HTMLElement, id: string, name: string, initialState: any, initialError: any, attrs: any = {}): BoundFieldBlock {
        return new this.blockClass(
            this,
            root,
            name,
            id,
            initialState,
            initialError,
            attrs,
        );
    }
}

export {
    BoundFieldBlock,
    FieldBlock,
};