import { Modal } from "../modal/modal";

type ChooserResponse = {
    html:         string;
    preview?:     string;
    pk?:          string;
    data?:        any;
    errors?:      string[];
}

type ChooserConfig = {
    title:      string;
    listurl:    string;
    createurl?:  string;
    modalClass?: string;
    onChosen?:   (value: string, previewText: string, data?: any) => void;
    onOpen?:     () => void;
    onClosed?:   () => void;
};

class Chooser {
    modal: Modal;
    modalWrapper: HTMLElement;
    config: ChooserConfig;


    constructor(config: ChooserConfig) {
        this.config = config;

        if (!this.config.modalClass) {
            this.config.modalClass = "godjango-modal-wrapper";
        }

        this.modalWrapper = document.getElementById(this.config.modalClass) as HTMLElement;
        if (!this.modalWrapper) {
            this.modalWrapper = document.createElement("div");
            this.modalWrapper.id = this.config.modalClass;
            this.modalWrapper.className = this.config.modalClass;
            document.body.appendChild(this.modalWrapper);
        }
    }

    disconnect() {
        this.modal.disconnect();
        (this.modal as any) = null;
    }

    async fetch(url: string, method: string = "GET", body?: any, headers?: HeadersInit): Promise<ChooserResponse> {


        let baseHeaders = {
            "Accept": "application/json",
            "X-Chooser-Caller-URL":  document.URL,
        }

        // "X-Chooser-Caller-Type": document.URL,
        // "X-Chooser-Caller-ID":   document.URL,


        const opts: RequestInit = {
            method: method,
            headers: {
                ...baseHeaders,
                ...headers,
            },
        }

        if (body && opts.method?.toUpperCase() !== "GET") {
            opts.body = body instanceof FormData ? body : JSON.stringify(body);
        }
        
        const request = new Request(url, opts);
        const response = await fetch(request);
        if (!response.ok) {
            throw new Error(`Failed to fetch ${url}: ${response.statusText}`);
        }

        var data: ChooserResponse = await response.json();
        if (!data.html && (!data.pk && !data.preview)) {
            throw new Error(`Invalid response from ${url}: missing html in ${Object.keys(data)}`);
        }

        if (data.errors && data.errors.length > 0) {
            for (const error of data.errors) {
                console.error(`Error from ${url}:`, error);
            }
        }

        return data;
    }

    private get searchForm(): HTMLFormElement | null {
        return this.modal.content.querySelector(".godjango-chooser-list-form");
    }

    async loadModalContent(url: string, method: string = "GET", body?: any, headers?: HeadersInit): Promise<ChooserResponse | null> {

        console.debug("Loading modal content from:", url);

        try {
            const data = await this.fetch(url, method, body, headers);

            if (data.pk) {
                return data;
            }

            this.modal.content = data.html;
        } catch (error) {
            console.error("Error loading modal content:", error);
        }

        return null;
    }

    select(value: string, previewText: string, data?: any) {
        if (!this.config.onChosen) {
            console.error("Chooser onChosen callback is not defined");
            return;
        }
        this.config.onChosen(value, previewText, data);
    }

    async setup() {
        this.modal.title = `<h1>${this.config.title}</h1>`;
        await this.showList();
    }

    async teardown() {
        this.modal.disconnect();
    }

    async open() {
        this.modal = new Modal(this.modalWrapper, {
            opened: true,
            executeScriptsOnSet: true,
            onOpen: () => {
                if (this.config.onOpen) {
                    this.config.onOpen();
                }
            },
            onClose: async (event) => {
                await this.teardown();

                if (this.config.onClosed) {
                    this.config.onClosed();
                }
            },
        });
        await this.setup();
    }

    async close() {
        this.modal.close();
        await this.teardown();
    }

    async showList(url: string = this.config.listurl) {
        await this.loadModalContent(url);

        var rows = this.modal.content.querySelectorAll(".godjango-chooser-list-group") as NodeListOf<HTMLElement>;
        rows.forEach((row) => {
            row.addEventListener("click", (e: Event) => {

                if ((e.target as HTMLElement).classList.contains("chooser-list-link") || (e.target as HTMLElement).closest(".chooser-list-link")) {
                    console.debug("Clicked on link inside chooser row, ignoring row click");
                    return;
                }
                
                e.stopPropagation();
                e.preventDefault();
                var value = row.dataset.chooserValue;
                var previewText = row.dataset.chooserPreview;
                this.select(value as string, previewText as string, JSON.parse(row.dataset.chooserData || "{}"));
                this.close();
            });
        });

        if (this.searchForm) {
            this.searchForm.addEventListener("submit", async (event) => {
                event.preventDefault();

                let url: string;
                const formData = new FormData(this.searchForm as HTMLFormElement);
                const searchParams = new URLSearchParams(formData as any);
                
                if (this.config.listurl.indexOf("?") !== -1) {
                    url = `${this.config.listurl}&${searchParams.toString()}`
                } else {
                    url = `${this.config.listurl}?${searchParams.toString()}`;
                }
                
                await this.showList(url);
            });
        }

        var links = this.modal.content.querySelectorAll(".pagination a, .chooser-list-link") as NodeListOf<HTMLAnchorElement>;
        links.forEach((link) => {
            link.addEventListener("click", async (event) => {
                event.preventDefault();

                const href = link.getAttribute("href");
                if (href) {
                    await this.showList(href);
                } else {
                    console.warn("Chooser link has no href:", link);
                }
            });
        });

        var createNewButton = this.modal.content.querySelector(".godjango-chooser-list-create a") as HTMLAnchorElement;
        if (createNewButton) {
            createNewButton.addEventListener("click", async (event) => {
                event.preventDefault();
                let createURL = this.config.createurl || createNewButton.href;
                await this.showCreate(createURL);
            });
        }
    }

    async showCreate(url: string = (this.config.createurl as string), method: string = "GET", body: any = null) {
        let data = await this.loadModalContent(url, method, body);
        if (data) {
            // this is the POST path
            this.select(data.pk as string, data.preview as string, data.data);
            await this.close();
            return;
        }

        const backToList = this.modal.content.querySelector("#back-to-list") as HTMLButtonElement;
        backToList.addEventListener("click", async (event) => {
            event.preventDefault();
            await this.showList();
        });

        const form = this.modal.content.querySelector("form") as HTMLFormElement;
        form.addEventListener("submit", async (event) => {
            event.preventDefault();

            const formData = new FormData(form);
            await this.showCreate(url, "POST", formData);
        });
    }
}

export {
    Chooser,
};
