import { Application, Controller } from "@hotwired/stimulus";
import sprintf from "./utils/sprintf";
import { AdminSite } from "./app/app";

export {};

declare global {
    interface Window {
        AdminSite: AdminSite,
        Stimulus: Application;
        StimulusController: typeof Controller;
        telepath: {
            register(name: any, constructor: any): void;
            unpack(objData: any): any;
        };
        getCookie: (name: string) => string | null;
        setCookie: (name: string, value: string, days: number) => void;
        sprintf: typeof sprintf;
        i18n: {
            gettext(str: string, ...args: any): string,
            ngettext(singular: string, plural: string, n: any, ...args: any): string,
        };
    }
}