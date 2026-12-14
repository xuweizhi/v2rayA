import Vue from "vue";
import VueI18n from "vue-i18n";
import messages, { localeLoaders } from "../locales";

Vue.use(VueI18n);

const supported = [...Object.keys(messages), ...Object.keys(localeLoaders)];
const preferred = [
  localStorage["_lang"],
  ...(navigator.languages || []).map((lang) => lang.split("-")[0]),
].find((lang) => supported.includes(lang));

const i18n = new VueI18n({
  locale: "en",
  messages,
  fallbackLocale: "en",
});

export async function ensureLocale(locale) {
  if (i18n.availableLocales.includes(locale)) return;
  if (!supported.includes(locale)) throw new Error("Unsupported language");
  let timer;
  try {
    // A stalled language download must not block the first mount indefinitely.
    const { default: dictionary } = await Promise.race([
      localeLoaders[locale](),
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error("Language timeout")), 10000);
      }),
    ]);
    i18n.setLocaleMessage(locale, dictionary);
  } finally {
    clearTimeout(timer);
  }
}

export const localeReady = ensureLocale(preferred || "en")
  .then(() => {
    i18n.locale = preferred || "en";
  })
  .catch((error) => {
    // Keep the saved preference for the next visit and mount in English.
    console.warn("Could not load the preferred language", error);
  });

export default i18n;
