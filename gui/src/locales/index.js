import zh from "./zh";
import en from "./en";

export default { zh, en };

export const localeLoaders = {
  fa: () => import("./fa-ir"),
  ru: () => import("./ru"),
  pt: () => import("./pt-br"),
};
