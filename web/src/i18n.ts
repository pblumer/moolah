export const locales = ["en", "de"] as const;
export type Locale = (typeof locales)[number];
export type Messages = Readonly<Record<string, string>>;

export function isLocale(value: unknown): value is Locale {
  return locales.some((locale) => locale === value);
}

/** Picks the first supported language, ignoring the region, or English. */
export function negotiate(preferred: readonly string[]): Locale {
  for (const tag of preferred) {
    const language = tag.toLowerCase().split("-")[0];
    if (isLocale(language)) return language;
  }
  return "en";
}

/** Fills {placeholders}. Unknown keys and placeholders stay visible. */
export function translate(messages: Messages, key: string, values: Messages = {}): string {
  const template = messages[key] ?? key;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => values[name] ?? match);
}
