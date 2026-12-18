// Amounts are decimal strings such as "-1234.50" and never become numbers.

/** The number of decimals people use for a currency. */
export function decimals(currency: string): number {
  return (
    new Intl.NumberFormat("en", { style: "currency", currency }).resolvedOptions().maximumFractionDigits ?? 2
  );
}

/**
 * Reads what people type: 1234.5, 1'234.50, 1.234,50 or 1,234.50. Returns
 * undefined if it is not an amount or has more decimals than the currency.
 */
export function parseAmount(text: string, places: number): string | undefined {
  const compact = text.trim().replace(/[\s’]/g, "'").replace(/^[−–]/, "-");
  const match = /^(-?)(\d+|\d{1,3}(?:([.,'])\d{3})(?:\3\d{3})*)(?:([.,])(\d+))?$/.exec(compact);
  if (!match) return undefined;
  const [, sign = "", whole = "", group, point, fraction = ""] = match;
  if (group !== undefined && group === point) return undefined;
  // This also refuses 1.234 for two decimals: thousands or a typing error?
  if (fraction.length > places) return undefined;
  const digits = whole.replace(/[.,']/g, "").replace(/^0+(?=\d)/, "");
  return sign + digits + (fraction ? `.${fraction}` : "");
}

export function negate(amount: string): string {
  return amount.startsWith("-") ? amount.slice(1) : `-${amount}`;
}

/** Formats without loss; the decimals are those of the text. */
export function formatAmount(amount: string, currency: string, locale: string): string {
  const digits = amount.split(".")[1]?.length ?? 0;
  return new Intl.NumberFormat(locale, {
    style: "currency",
    currency,
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(amount as `${number}`);
}

/** The regional variant of a language that the person uses, if any. */
export function regional(locale: string, languages: readonly string[]): string {
  return languages.find((tag) => tag === locale || tag.startsWith(`${locale}-`)) ?? locale;
}
