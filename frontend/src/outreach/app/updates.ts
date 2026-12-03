import { invoke } from "./native";

/** The running app's version ("dev" outside a release build); SiteMoment updates itself. */
export const appVersion = () => invoke<string>("app_version");
