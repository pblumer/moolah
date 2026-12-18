// The names of accounts and categories that transactions and reports refer to.

import { type Account, api, type Category } from "./api.ts";
import { load } from "./content.ts";

export interface Names {
  accounts: Map<string, Account>;
  categories: Map<string, Category>;
}

export const noNames = (): Names => ({ accounts: new Map(), categories: new Map() });

export function loadNames(): Promise<Names | undefined> {
  return load(async (space) => {
    const [accounts, categories] = await Promise.all([api.accounts(space), api.categories(space)]);
    const byId = <T extends { id: string }>(all: T[]) => new Map(all.map((one) => [one.id, one]));
    return { accounts: byId(accounts), categories: byId(categories) };
  });
}

export function categoryName(names: Names, id: string): string {
  const one = names.categories.get(id);
  const parent = one?.parent_id ? `${categoryName(names, one.parent_id)} › ` : "";
  return parent + (one?.name ?? "");
}

export const accountName = (names: Names, id: string) => names.accounts.get(id)?.name ?? "";
