import type { Mapping } from "./mapping.ts";

export interface State {
  /** At the door for other devices, "closed" stands for the first three. */
  state: "no_data" | "locked" | "needs_owner" | "closed" | "signed_out" | "signed_in";
  person?: Person;
  /** Only in the answer to unlocking an instance without owner. */
  setup_token?: string;
}

export interface Person extends Appearance {
  id: string;
  login_name: string;
  locale: string;
  administrator: boolean;
}

/** How the interface looks for a person. */
export interface Appearance {
  theme: string;
  scheme: string;
}

/** What a person chooses for themselves. */
export interface Personal {
  locale: string;
  time_zone: string;
}

/** What the administrator chooses for the instance. */
export interface Defaults {
  currency: string;
  fiscal_year_start_month: number;
}

export interface Settings extends Personal, Defaults {}

export interface Session {
  id: string;
  /** Such as "Firefox, Linux", or empty. */
  device: string;
  /** Signed in over the address for other devices. */
  remote: boolean;
  created: string;
  last_seen: string;
  current: boolean;
}

/** Somebody who can sign in, as the administrator sees them. */
/** What the administrator chose: 0 days means only on request. */
export interface BackupPlan {
  folder: string;
  days: number;
  keep: number;
}

export interface Backups {
  /** Missing until somebody chose a folder. */
  plan?: BackupPlan;
  /** False on other devices, which do not learn the folder and the files. */
  changeable: boolean;
  running: boolean;
  overdue: boolean;
  same_disk: boolean;
  last?: string;
  next?: string;
  failed?: string;
  /** The code of an error. */
  failure?: string;
  files: { name: string; made: string; size: number }[];
}

export interface Member {
  id: string;
  login_name: string;
  administrator: boolean;
  created: string;
  signed_in?: string;
  blocked?: string;
}

export type Role = "owner" | "editor" | "reviewer" | "viewer";

/** Somebody in a space, as the other members see them. */
export interface SpaceMember {
  id: string;
  login_name: string;
  role: Role;
  since: string;
  you: boolean;
}

export interface Invitation {
  id: string;
  role: Role;
  invited_by: string;
  created: string;
  expires: string;
}

/** What somebody with a link learns before joining. */
export interface Offer extends Defaults {
  space: string;
  role: Role;
  invited_by: string;
  expires: string;
}

/** One entry of the audit trail. Names are those of today. */
export interface ActivityEvent {
  id: string;
  at: string;
  action: string;
  outcome: "success" | "denied" | "failure";
  /** Also that of an agent; missing if the program did it itself. */
  person?: string;
  agent?: string;
  name?: string;
  month?: string;
  transaction_id?: string;
  date?: string;
  import_id?: string;
}

export interface ActivityPage {
  events: ActivityEvent[];
  next?: string;
}

export interface SpaceDetails {
  name: string;
  currency: string;
  fiscal_year_start_month: number;
  /** Whether the files of new imports are stored. */
  keep_originals: boolean;
  /** After how many months all kept files are deleted; 0 for never. */
  keep_months: number;
  /** A language model on this computer that suggests categories; empty when off. */
  model_address?: string;
  model_name?: string;
}

export interface Space extends SpaceDetails {
  id: string;
  kind: "private" | "shared";
  version: number;
  role: "owner" | "editor" | "reviewer" | "viewer";
}

export type AgentLevel = "read" | "propose" | "book";

export interface AgentGrant {
  space_id: string;
  level: AgentLevel;
  /** For booking only, like the limits. */
  accounts: string[];
  categories: string[];
  /** An exact decimal number in the currency of the space. */
  max?: string;
  per_day?: number;
}

export interface Agent {
  id: string;
  name: string;
  created: string;
  expires: string;
  revoked?: string;
  last_used?: string;
  version: number;
  grants: AgentGrant[];
}

export interface AgentInput {
  name: string;
  /** Only for a new key. */
  days?: number;
  grants: AgentGrant[];
}

export interface AccountDetails {
  name: string;
  institution: string;
  reference: string;
}

export interface Account extends AccountDetails {
  id: string;
  kind: "bank" | "cash" | "card";
  currency: string;
  closed: boolean;
  version: number;
  /** An exact decimal number; debts are negative. */
  balance: string;
}

export interface NewAccount extends AccountDetails {
  operation: string;
  kind: string;
  currency: string;
  opening_balance: string;
  opening_date: string;
}

export interface Category {
  id: string;
  type: "income" | "expense";
  name: string;
  parent_id?: string;
  closed: boolean;
  version: number;
  /** Collects imported rows without a category. */
  uncategorized?: boolean;
}

export interface NewCategory {
  operation: string;
  type: string;
  name: string;
  parent_id: string;
}

export type TransactionKind =
  "expense" | "income" | "transfer" | "refund" | "opening" | "sent" | "received" | "exchange" | "journal";

export interface Part {
  category_id: string;
  amount: string;
}

export interface Money {
  currency: string;
  amount: string;
}

export interface TransactionInput {
  operation: string;
  kind: TransactionKind;
  date: string;
  account_id: string;
  to_account_id: string;
  amount: string;
  parts: Part[];
  refunds: string;
  /** What arrives in an exchange. */
  to_amount?: string;
  original_amount?: string;
  original_currency?: string;
  /** Both are set to record the two sides of a movement at once. */
  other_space_id?: string;
  other_account_id?: string;
  /** Only for a new transaction. */
  labels?: LabelInput;
}

export interface Transaction {
  id: string;
  version: string;
  kind: TransactionKind;
  date: string;
  account_id: string;
  to_account_id?: string;
  currency: string;
  amount: string;
  /** What arrived in an exchange. */
  to_amount?: Money;
  /** What was paid abroad. */
  original?: Money;
  parts: Part[];
  refunds?: string;
  corrected: boolean;
  deleted: boolean;
  /** Only for current movements between spaces. */
  link?: "open" | "linked" | "reversed";
  /** Missing if there never were any. */
  labels?: Labels;
}

export interface Candidate extends Transaction {
  space_id: string;
  account_name: string;
}

export interface TransactionPage {
  transactions: (Transaction & { change: string; balance?: string })[];
  next?: string;
}

export interface TransactionHistory extends Transaction {
  versions: (Transaction & {
    created_by: string;
    created_at: string;
    ended_by?: string;
    ended_at?: string;
  })[];
  label_changes: (Labels & { created_by: string; created_at: string })[];
  refunded_by: Transaction[];
  /** The other side of a movement, if the person may see it. */
  other?: { space_id: string; transaction_id: string; can_change: boolean };
}

export interface MonthTotals {
  currency: string;
  income: string;
  expenses: string;
  net: string;
  sent: string;
  received: string;
  categories: Part[];
}

/** A command an agent proposed; its texts come from the agent. */
export interface AgentProposal {
  id: string;
  agent_id: string;
  agent_name: string;
  operation: string;
  /** transaction.record, inbox.categorize or transaction.delete. */
  kind: string;
  /** A transaction to record, a list of categories to choose, or
   * [transaction id, version] of one to reverse. */
  input: unknown;
  hash: string;
  reasons: string[];
  why: string;
  created: string;
  expires: string;
  state: "proposed" | "booked" | "refused" | "expired";
  decided?: string;
  transaction_id?: string;
}

export interface LabelInput {
  note: string;
  counterparty: string;
  tags: string[];
}

export interface Labels extends LabelInput {
  revision: number;
}

/** In the currency of the space. */
export interface Month extends MonthTotals {
  /** What is missing in the totals because there is no rate. */
  unconverted: MonthTotals[];
  foreign: boolean;
  /** Missing if it is not known. */
  difference?: string;
  rates: UsedRate[];
}

export interface Worth {
  date: string;
  currency: string;
  total: string;
  accounts: Record<string, string>;
  unconverted: Money[];
  rates: UsedRate[];
}

export type Sums = Omit<MonthTotals, "categories">;

/** One space in the sums over several. */
export interface TogetherPart {
  id: string;
  name: string;
  kind: string;
  worth: string;
  worth_unconverted: Money[];
  month: Sums;
  month_unconverted: Sums[];
  worth_rates: UsedRate[];
  month_rates: UsedRate[];
}

/** The spaces of a person added up, for this person alone. */
export interface Together {
  date: string;
  currency: string;
  worth: string;
  month: Sums;
  complete: boolean;
  spaces: TogetherPart[];
  excluded: { id: string; name: string; kind: string }[];
}

export interface WorthAt {
  date: string;
  currency: string;
  total: string;
  complete: boolean;
}

export interface NewRate {
  operation: string;
  date: string;
  base: string;
  quote: string;
  value: string;
  source: string;
}

/** One unit of base is worth value of quote. */
export interface Rate extends Omit<NewRate, "operation"> {
  id: string;
}

export interface UsedRate extends Rate {
  outdated: boolean;
}

type Versioned = { id: string; version: number };

export interface NewPerson {
  login_name: string;
  password: string;
  settings: Settings;
}

export interface Owner extends NewPerson {
  setup_token: string;
}

/** Carries an error code of the server, or "network". */
export type RowState = "new" | "present" | "uncertain" | "faulty";
/** What booking does with a row; empty if a person must decide. */
export type RowAction = "" | "book" | "skip" | "connect";
export type RowResult = "book" | "connect" | "undecided" | "present" | "skip" | "faulty";

export interface Import {
  id: string;
  account_id: string;
  format: string;
  mapping?: Mapping;
  account_ending: string;
  statements: { from?: string; to?: string; ignored?: number[]; problems?: string[] }[];
  state: "draft" | "booked" | "undone";
  created_by: string;
  created_at: string;
  row_count: number;
  /** In bytes; 0 if the file is not kept. */
  original_size: number;
  /** The day on which the kept file is deleted, if there is one. */
  original_until?: string;
}

export interface ImportReview extends Import {
  /** A booked import with the same file. */
  booked_as?: string;
  /** Names what the person saw; every change of a draft needs it. */
  review?: string;
  states: Partial<Record<RowState, number>>;
  /** Counts every row once. */
  results: Partial<Record<RowResult, number>>;
  /** Rows whose suggested category can be accepted. */
  suggested: number;
}

/** The texts come from a file and are only shown as they are. */
export interface ImportRow {
  number: number;
  position: number;
  booked: string;
  amount?: Money;
  original?: Money;
  text: string;
  counterparty: string;
  bank_reference?: string;
  payment_reference?: string;
  problems: string[];
  notes: string[];
  state: RowState;
  reason?: string;
  match?: Transaction;
  candidates: Transaction[];
  /** Without a transaction, the other side is in a draft. */
  counterparts: { account_id: string; date: string; transaction?: Transaction }[];
  action: RowAction;
  transfer_account_id?: string;
  /** The choice of a person, or otherwise that of a rule. */
  category_id?: string;
  category_chosen: boolean;
  suggestion?: Suggestion;
  connect_id?: string;
  transaction_id?: string;
  released: boolean;
}

/** Conditions and results of a rule; empty ones do not count. */
export interface RuleInput {
  enabled: boolean;
  counterparty: string;
  text: string;
  min: string;
  max: string;
  currency: string;
  account_id: string;
  category_id: string;
  set_counterparty: string;
  tags: string[];
}

export interface Rule extends RuleInput {
  id: string;
  version: number;
  changed_by: string;
  changed_at: string;
}

/** What is proposed for a payment, by a rule or by numbers. */
export interface Suggestion {
  rule_id?: string;
  other_rule_ids: string[];
  counterparty?: string;
  tags: string[];
  category_id?: string;
  by_rule: boolean;
  count?: number;
  total?: number;
}

export interface InboxItem extends Transaction {
  suggestion?: Suggestion;
}

export interface RowChoice {
  number: number;
  action: RowAction;
  category_id: string;
  category_chosen: boolean;
  transaction_id: string;
  transfer_account_id: string;
}

export interface BalanceComparison {
  bank: string;
  ledger: string;
  difference: string;
}

/** Balances of a statement compared with what is recorded. */
export interface Reconciliation {
  from: string;
  to: string;
  opening?: BalanceComparison;
  closing?: BalanceComparison;
  suggested_opening?: { date: string; amount: string; replaces?: Transaction };
  later_opening?: Transaction;
  unconfirmed: { transaction: Transaction; change: string }[];
  changed: { transaction: Transaction; change: string }[];
  left_out: number;
}

export interface ImportInput {
  operation: string;
  account_id: string;
  /** In base64. */
  file: string;
  mapping?: Mapping | undefined;
  part: number;
}

/** The first rows of a text file. */
export interface FileColumns {
  separator: string;
  rows: { line: number; cells: string[] }[];
}

/** An account in a file that has several. */
export interface FilePart {
  part: number;
  account_ending: string;
  currency: string;
  rows: number;
}

/** A revision of a budget without its amounts. */
export interface BudgetAbout {
  id: string;
  number: number;
  state: "draft" | "adopted" | "archived";
  version: number;
  created_by: string;
  created_at: string;
  adopted_by?: string;
  adopted_at?: string;
}

export interface Budget {
  first_month: string;
  currency: string;
  /** The newest first. */
  revisions: BudgetAbout[];
}

/** Has a category, or is for payments to or from other spaces. */
export interface BudgetLine {
  category_id?: string;
  movement?: "sent" | "received";
  /** Twelve exact decimal numbers. */
  amounts: string[];
}

export interface BudgetYear {
  amounts: string[];
  total: string;
}

export interface BudgetRevision extends BudgetAbout {
  first_month: string;
  currency: string;
  lines: (BudgetLine & BudgetYear)[];
  totals: Record<"income" | "expenses" | "sent" | "received" | "left", BudgetYear>;
  /** What the draft was started with; changes by hand do not change it. */
  proposal?: BudgetProposal;
}

/** What a person can choose for a proposal. The server fills in empty lists. */
export interface ProposalSettings {
  today: string;
  first_month: string;
  accounts: string[];
  /** 12 or 24 months until the last complete one; 0 lets the server choose. */
  span: number;
  months: string[];
  /** Transactions */
  left_out: string[];
  /** Categories */
  season: string[];
}

export interface ProposedLine extends BudgetLine {
  /** Of the used months, without recurring payments and what is left out. */
  rest: string;
  average: string;
  monthly: string;
  left_out: string;
  recurring: {
    id: string;
    counterparty: string;
    interval: number;
    amount: string;
    times: number;
    paid?: string;
  }[];
  /** Both years have the same pattern. */
  season: boolean;
  /** The pattern is used. */
  seasonal: boolean;
  trend?: { before: string; recent: string };
}

/** Calculated from the history, with the reasons for everything. */
export interface BudgetProposal {
  settings: ProposalSettings;
  currency: string;
  accounts: { id: string; regular: boolean; used: boolean }[];
  months: { month: string; complete: boolean; recorded: boolean; used: boolean; missing: string[] }[];
  lines: ProposedLine[];
  one_offs: {
    transaction_id: string;
    date: string;
    counterparty: string;
    category_id: string;
    amount: string;
    left_out: boolean;
  }[];
  undecided_recurring: number;
  skipped: { reason: "uncategorized" | "closed" | "negative"; category_id: string; amount: string }[];
  unconverted: { currency: string; count: number }[];
}

export interface Year {
  amounts: string[];
  total: string;
}

/** An estimate is absent if there is neither a plan nor a history for it. */
export interface ForecastEstimate {
  happened: Year;
  /** Only if all twelve months have a budget. */
  budget?: Year;
  planned?: Year;
  usual?: Year;
}

export interface ForecastRow extends ForecastEstimate {
  category_id?: string;
  movement?: "sent" | "received";
  /** Recurring payments until the end of this month that did not arrive. */
  due: { recurring_id: string; counterparty: string; date: string; amount: string }[];
}

export interface GoalInput {
  name: string;
  amount: string;
  currency: string;
  /** YYYY-MM-DD, or empty. */
  due: string;
  /** The whole balance counts; empty for amounts by hand. */
  account_id: string;
  parts: { account_id: string; amount: string }[];
}

export interface Goal extends GoalInput {
  id: string;
  version: number;
  changed_by: string;
  changed_at: string;
  saved: string;
  missing: string;
  months: number;
  per_month: string | null;
}

export interface Goals {
  today: string;
  currency: string;
  goals: Goal[];
  over: { account_id: string; assigned: string; balance: string }[];
  money: string;
  left_out: string[];
  reserved: string;
  assigned: string;
  free: string;
  per_month: string;
  left: string | null;
  estimate: "planned" | "usual" | "";
}

export interface ScenarioChange {
  kind: "once" | "regular" | "instead" | "recurring";
  category_id: string;
  recurring_id: string;
  /** YYYY-MM */
  from: string;
  to: string;
  amount: string;
  note: string;
}

export interface ScenarioInput {
  name: string;
  changes: ScenarioChange[];
}

export interface Scenario extends ScenarioInput {
  id: string;
  version: number;
  changed_by: string;
  changed_at: string;
}

export interface ScenarioSide {
  left: Year;
  low: { date: string; amount: string };
  end: string;
}

export interface ScenarioEstimate {
  without: ScenarioSide | null;
  with: ScenarioSide | null;
  lines: { category_id?: string; movement?: string; by: Year }[];
}

export interface ScenarioComparison {
  scenario: Scenario;
  settings: { today: string; first_month: string; complete: string[] };
  currency: string;
  months: string[];
  open: boolean[];
  planned: ScenarioEstimate | null;
  usual: ScenarioEstimate | null;
}

export interface Forecast {
  currency: string;
  /** Something is still expected in open months. */
  months: { month: string; open: boolean; missing: string[]; budgeted: boolean }[];
  rows: ForecastRow[];
  totals: Record<"income" | "expenses" | "sent" | "received" | "left", ForecastEstimate>;
  /** Happened without an exchange rate, and therefore not in the rows. */
  missing: (Flow & { currency: string })[];
  basis: BudgetProposal;
}

/** What the monthly reports say about two years; nothing is estimated. */
export interface Trend {
  today: string;
  currency: string;
  category_id: string;
  /** 24, oldest first; the last one is that of today. */
  months: string[];
  lines: {
    /** "income", "expenses", "left" or the category. */
    key: string;
    amounts: string[];
    /** The same months a year earlier. */
    year_before: string[];
    /** The twelve months before that of today. */
    year: string;
    /** The twelve months before those. */
    before: string;
  }[];
  unconverted: string[];
}

export interface KeptForecast {
  id: string;
  note: string;
  kept_by: string;
  kept_at: string;
  program: string;
  method: number;
  today: string;
  first_month: string;
  currency: string;
}

export interface KeptRow {
  category_id?: string;
  movement?: "sent" | "received";
  kept: ForecastEstimate;
  /** What happened by now. */
  now: Year;
  /** Of the compared months. */
  sums: { planned: string | null; usual: string | null; happened: string };
}

export interface KeptComparison {
  kept: KeptForecast;
  today: string;
  months: { month: string; open: boolean; over: boolean; missing: string[]; compared: boolean }[];
  rows: KeptRow[];
  totals: Record<"income" | "expenses" | "sent" | "received" | "left", KeptRow>;
  unconverted: string[];
}

export interface TransferInput {
  state: "confirmed" | "rejected";
  from_id: string;
  to_id: string;
  interval: number;
  due: string;
  /** Empty for a card bill: what the card owed at the end of the month before. */
  amount: string;
  currency: string;
}

export interface Transfer extends TransferInput {
  id: string;
  version: number;
  changed_by: string;
  changed_at: string;
  last?: RecurringPayment;
}

export interface TransferCandidate extends Omit<TransferInput, "state"> {
  payments: RecurringPayment[];
}

/** Something that may be wrong, with its reason in numbers. */
export interface Finding {
  kind: "high" | "new" | "duplicate" | "changed" | "missing";
  subject: string;
  transaction_id: string;
  recurring_id: string;
  date: string;
  account_id: string;
  counterparty: string;
  category_id: string;
  amount: string;
  currency: string;
  usual: string | null;
  low: string | null;
  count: number;
  other: string;
  recorded: string;
}

export interface Unusual {
  today: string;
  window: number;
  findings: Finding[];
  fine: Finding[];
}

/** What to set aside for an expense that comes less often than monthly. */
export interface Reserve {
  recurring_id: string;
  counterparty: string;
  category_id: string;
  account_id: string;
  interval: number;
  previous: string;
  next: string;
  amount: string;
  monthly: string;
  months: number;
  now: string;
  currency: string;
}

export interface Reserves {
  today: string;
  reserves: Reserve[];
  totals: { monthly: string; now: string; currency: string }[];
}

export interface TransferOverview {
  confirmed: Transfer[];
  rejected: Transfer[];
  candidates: TransferCandidate[];
}

export interface BalancePoint {
  date: string;
  amount: string;
}

export interface BalanceCourse {
  /** The first day that is not recorded; absent if all are. */
  first?: string;
  /** The balance at the end of each day from the first on. */
  days: string[];
  low: BalancePoint;
  end: string;
  /** The first day under the limit, with what is expected on it. */
  below?: BalancePoint;
  changes: { kind: "payment" | "transfer" | "bill" | "rest"; of: string; amount: string }[];
}

export interface Balances {
  currency: string;
  accounts: {
    account_id: string;
    currency: string;
    recorded: string;
    start: string;
    limit: string | null;
    limit_version: number;
    planned?: BalanceCourse;
    usual?: BalanceCourse;
  }[];
  total: { planned?: BalanceCourse; usual?: BalanceCourse; unconverted: string[] };
  unplaced: string[];
}

export interface ComparisonValues {
  planned: string;
  actual: string;
  /** Actual less planned. */
  difference: string;
}

export interface ComparisonPair {
  month: ComparisonValues;
  /** From the first month of the budget. */
  to_date: ComparisonValues;
}

export interface ComparisonRow extends ComparisonPair {
  category_id?: string;
  movement?: "sent" | "received";
  budgeted: boolean;
}

export type Flow = Record<"income" | "expenses" | "sent" | "received", string>;

/** What was planned and what happened, in the currency of the budget. */
export interface Comparison {
  first_month: string;
  month: string;
  currency: string;
  rows: ComparisonRow[];
  totals: Record<"income" | "expenses" | "sent" | "received" | "left", ComparisonPair>;
  /** Without an exchange rate, and therefore not in the rows. */
  missing: { currency: string; month: Flow; to_date: Flow }[];
}

/** A payment that comes back, as a person enters it. */
export interface RecurringInput {
  state: "confirmed" | "rejected";
  counterparty: string;
  category_id: string;
  /** Months from one to the next. */
  interval: number;
  /** Any day on which it is or was due. */
  due: string;
  amount: string;
  currency: string;
}

export interface RecurringPayment {
  transaction_id: string;
  date: string;
  amount: string;
  currency: string;
}

export interface Recurring extends RecurringInput {
  id: string;
  version: number;
  changed_by: string;
  changed_at: string;
  /** The newest payment, if it was recognized. */
  last?: RecurringPayment;
}

export interface RecurringCandidate extends Omit<RecurringInput, "state"> {
  /** Oldest first. */
  payments: RecurringPayment[];
}

export interface RecurringOverview {
  confirmed: Recurring[];
  rejected: Recurring[];
  candidates: RecurringCandidate[];
  due: { recurring_id: string; date: string }[];
}

/** More about some errors. */
export interface ErrorDetails {
  accounts?: FilePart[];
  transactions?: string[];
}

export class ApiError extends Error {
  readonly code: string;
  readonly details: ErrorDetails;

  constructor(code: string, details: ErrorDetails = {}) {
    super(code);
    this.code = code;
    this.details = details;
  }
}

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  let response: Response;
  try {
    response = await fetch(`/api/v1/${path}`, {
      method,
      ...(body === undefined
        ? {}
        : { body: JSON.stringify(body), headers: { "Content-Type": "application/json" } }),
    });
  } catch {
    throw new ApiError("network");
  }
  if (response.ok) return response;
  const { error } = (await response.json().catch(() => ({}))) as {
    error?: { code?: string } & ErrorDetails;
  };
  throw new ApiError(error?.code ?? "internal", error);
}

async function call(method: string, path: string, body?: unknown): Promise<unknown> {
  const response = await send(method, path, body);
  return response.status === 204 ? undefined : response.json().catch(() => ({}));
}

async function download(path: string, body: unknown): Promise<Blob> {
  const response = await send("POST", path, body);
  return response.blob().catch(() => {
    throw new ApiError("network");
  });
}

export const api = {
  state: () => call("GET", "session") as Promise<State>,
  signIn: (login_name: string, password: string) =>
    call("POST", "session", { login_name, password }) as Promise<State>,
  currencies: () => call("GET", "currencies") as Promise<string[]>,
  prepare: (setup_token: string, passphrase: string) =>
    call("POST", "setup/prepare", { setup_token, passphrase }) as Promise<{ recovery_key: string }>,
  finish: (owner: Owner, confirmation: string) =>
    call("POST", "setup/finish", { ...owner, confirmation }) as Promise<State>,
  createOwner: (owner: Owner) => call("POST", "owner", owner) as Promise<State>,
  unlock: (passphrase: string) => call("POST", "unlock", { passphrase }) as Promise<State>,
  offer: (token: string) => call("POST", "invitation", { token }) as Promise<Offer>,
  joinAsNew: (token: string, person: NewPerson) =>
    call("POST", "invitation/person", { token, ...person }) as Promise<State>,
  join: (token: string) => call("POST", "invitation/membership", { token }) as Promise<{ space_id: string }>,
  members: (space: string) => call("GET", `spaces/${space}/members`) as Promise<{ members: SpaceMember[] }>,
  changeRole: (space: string, member: string, role: string) =>
    call("PUT", `spaces/${space}/members/${member}`, { role }),
  removeMember: (space: string, member: string) => call("POST", `spaces/${space}/members/${member}/removal`),
  leaveSpace: (space: string) => call("POST", `spaces/${space}/leaving`),
  invitations: (space: string) =>
    call("GET", `spaces/${space}/invitations`) as Promise<{ invitations: Invitation[] }>,
  /** The token for the link is shown once. */
  invite: (space: string, role: string) =>
    call("POST", `spaces/${space}/invitations`, { role }) as Promise<{ token: string; address: string }>,
  withdrawInvitation: (space: string, id: string) =>
    call("POST", `spaces/${space}/invitations/${id}/withdrawal`),
  settings: () => call("GET", "settings") as Promise<Settings>,
  saveSettings: (settings: Personal) => call("PUT", "settings", settings) as Promise<Personal>,
  saveDefaults: (defaults: Defaults) => call("PUT", "defaults", defaults),
  changePassword: (current: string, next: string) => call("PUT", "password", { current, new: next }),
  sessions: () => call("GET", "sessions") as Promise<{ sessions: Session[] }>,
  endSession: (id: string) => call("POST", `sessions/${id}/ending`),
  people: () => call("GET", "people") as Promise<{ people: Member[] }>,
  decidePerson: (id: string, decision: "blocking" | "unblocking" | "administration") =>
    call("POST", `people/${id}/${decision}`),
  backups: () => call("GET", "backups") as Promise<Backups>,
  saveBackups: (plan: BackupPlan) => call("PUT", "backups", plan),
  startBackup: () => call("POST", "backups"),
  saveAppearance: (appearance: Appearance) => call("PUT", "appearance", appearance) as Promise<Appearance>,
  together: (month: string) => call("GET", `together/${month}`) as Promise<Together>,
  saveTogether: (currency: string, spaces: string[]) => call("PUT", "together", { currency, spaces }),
  spaces: () => call("GET", "spaces") as Promise<Space[]>,
  agents: () =>
    call("GET", "agents") as Promise<{
      agents: Agent[];
      default_days: number;
      max_days: number;
      address: string;
    }>,
  /** The key is shown once. */
  createAgent: (input: AgentInput) =>
    call("POST", "agents", input) as Promise<{ agent: Agent; token: string }>,
  changeAgent: (agent: Agent, input: AgentInput) =>
    call("PUT", `agents/${agent.id}`, { version: agent.version, ...input }) as Promise<Agent>,
  renewAgent: (agent: Agent, days: number) =>
    call("POST", `agents/${agent.id}/renewal`, { version: agent.version, days }) as Promise<{
      agent: Agent;
      token: string;
    }>,
  revokeAgent: (agent: Agent) =>
    call("POST", `agents/${agent.id}/revocation`, { version: agent.version }) as Promise<Agent>,
  createSpace: (kind: string, details: SpaceDetails) =>
    call("POST", "spaces", { kind, ...details }) as Promise<Space>,
  updateSpace: ({ id, version }: Space, details: SpaceDetails) =>
    call("PUT", `spaces/${id}`, { version, ...details }) as Promise<Space>,
  accounts: (space: string) => call("GET", `spaces/${space}/accounts`) as Promise<Account[]>,
  createAccount: (space: string, account: NewAccount) =>
    call("POST", `spaces/${space}/accounts`, account) as Promise<Account>,
  categories: (space: string) => call("GET", `spaces/${space}/categories`) as Promise<Category[]>,
  createCategory: (space: string, category: NewCategory) =>
    call("POST", `spaces/${space}/categories`, category) as Promise<Category>,
  addStarterCategories: (space: string) =>
    call("POST", `spaces/${space}/categories/starter`) as Promise<Category[]>,
  /** Also for categories. */
  updateAccount: <T extends Versioned>(space: string, { id, version }: T, details: AccountDetails) =>
    call("PUT", `spaces/${space}/accounts/${id}`, { version, ...details }) as Promise<T>,
  /** Also for categories. */
  setState: <T extends Versioned>(space: string, { id, version }: T, closed: boolean, confirmed: boolean) =>
    call("PUT", `spaces/${space}/accounts/${id}/state`, { version, closed, confirmed }) as Promise<T>,
  transactions: (space: string, account: string, after: string, deleted: boolean) =>
    call(
      "GET",
      `spaces/${space}/accounts/${account}/transactions?${new URLSearchParams({ after, deleted: String(deleted) })}`,
    ) as Promise<TransactionPage>,
  transaction: (space: string, id: string) =>
    call("GET", `spaces/${space}/transactions/${encodeURIComponent(id)}`) as Promise<TransactionHistory>,
  search: (space: string, query: Record<string, string>) =>
    call("GET", `spaces/${space}/search?${new URLSearchParams(query)}`) as Promise<{
      transactions: Transaction[];
      next?: string;
    }>,
  /** Those used so far. */
  labels: (space: string) =>
    call("GET", `spaces/${space}/labels`) as Promise<{ counterparties: string[]; tags: string[] }>,
  setLabels: (space: string, { id, labels }: Transaction, operation: string, input: LabelInput) =>
    call("PUT", `spaces/${space}/transactions/${id}/labels`, {
      operation,
      revision: labels?.revision ?? 0,
      ...input,
    }) as Promise<TransactionHistory>,
  record: (space: string, input: TransactionInput) =>
    call("POST", `spaces/${space}/transactions`, input) as Promise<TransactionHistory>,
  correct: (space: string, { id, version }: Transaction, input: TransactionInput) =>
    call("PUT", `spaces/${space}/transactions/${id}`, { version, ...input }) as Promise<TransactionHistory>,
  deleteTransaction: (space: string, { id, version }: Transaction, operation: string) =>
    call("POST", `spaces/${space}/transactions/${id}/deletion`, {
      operation,
      version,
    }) as Promise<TransactionHistory>,
  candidates: (space: string, id: string) =>
    call("GET", `spaces/${space}/transactions/${id}/candidates`) as Promise<Candidate[]>,
  link: (
    space: string,
    { id, version }: Transaction,
    other: Candidate,
    operation: string,
    confirmed: boolean,
  ) =>
    call("PUT", `spaces/${space}/transactions/${id}/link`, {
      operation,
      version,
      confirmed,
      other: { space_id: other.space_id, transaction_id: other.id, version: other.version },
    }) as Promise<TransactionHistory>,
  unlink: (space: string, { id, version }: Transaction, operation: string) =>
    call("POST", `spaces/${space}/transactions/${id}/unlinking`, {
      operation,
      version,
    }) as Promise<TransactionHistory>,
  month: (space: string, month: string) => call("GET", `spaces/${space}/months/${month}`) as Promise<Month>,
  worth: (space: string) => call("GET", `spaces/${space}/worth`) as Promise<Worth>,
  /** At the end of the last months, oldest first; the last one is today. */
  worthHistory: (space: string) => call("GET", `spaces/${space}/worth/history`) as Promise<WorthAt[]>,
  rates: (space: string) => call("GET", `spaces/${space}/rates`) as Promise<Rate[]>,
  addRate: (space: string, rate: NewRate) => call("POST", `spaces/${space}/rates`, rate) as Promise<Rate>,
  correctRate: (space: string, { id }: Rate, input: { operation: string; value: string; source: string }) =>
    call("PUT", `spaces/${space}/rates/${id}`, input) as Promise<Rate>,
  deleteRate: (space: string, { id }: Rate, operation: string) =>
    call("POST", `spaces/${space}/rates/${id}/deletion`, { operation }),
  imports: (space: string) => call("GET", `spaces/${space}/imports`) as Promise<Import[]>,
  fileColumns: (space: string, file: string, separator: string) =>
    call("POST", `spaces/${space}/imports/columns`, { file, separator }) as Promise<FileColumns>,
  prepareImport: (space: string, input: ImportInput) =>
    call("POST", `spaces/${space}/imports`, input) as Promise<ImportReview>,
  import: (space: string, id: string) =>
    call("GET", `spaces/${space}/imports/${encodeURIComponent(id)}`) as Promise<ImportReview>,
  importRows: (space: string, id: string, after: number, state: string) =>
    call(
      "GET",
      `spaces/${space}/imports/${encodeURIComponent(id)}/rows?${new URLSearchParams({ after: String(after), state })}`,
    ) as Promise<{ review?: string; rows: ImportRow[]; next?: number }>,
  reconcile: (space: string, id: string) =>
    call("GET", `spaces/${space}/imports/${encodeURIComponent(id)}/reconciliation`) as Promise<
      Reconciliation[]
    >,
  chooseRows: (space: string, { id, review }: ImportReview, rows: RowChoice[]) =>
    call("PUT", `spaces/${space}/imports/${id}/rows`, { review, rows }) as Promise<ImportReview>,
  acceptSuggestions: (space: string, { id, review }: ImportReview) =>
    call("POST", `spaces/${space}/imports/${id}/suggestions`, { review }) as Promise<ImportReview>,
  rules: (space: string) => call("GET", `spaces/${space}/rules`) as Promise<Rule[]>,
  addRule: (space: string, operation: string, rule: RuleInput) =>
    call("POST", `spaces/${space}/rules`, { operation, ...rule }) as Promise<Rule[]>,
  orderRules: (space: string, ids: string[]) =>
    call("PUT", `spaces/${space}/rules`, { ids }) as Promise<Rule[]>,
  changeRule: (space: string, { id, version }: Rule, rule: RuleInput) =>
    call("PUT", `spaces/${space}/rules/${id}`, { version, ...rule }) as Promise<Rule[]>,
  deleteRule: (space: string, { id, version }: Rule) =>
    call("POST", `spaces/${space}/rules/${id}/deletion`, { version }) as Promise<Rule[]>,
  inbox: (space: string, after: string) =>
    call("GET", `spaces/${space}/inbox?${new URLSearchParams(after ? { after } : {})}`) as Promise<{
      transactions: InboxItem[];
      next?: string;
    }>,
  proposals: (space: string) => call("GET", `spaces/${space}/proposals`) as Promise<AgentProposal[]>,
  decideProposal: (space: string, { id, hash }: AgentProposal, decision: "approval" | "refusal") =>
    call("POST", `spaces/${space}/proposals/${encodeURIComponent(id)}/${decision}`, {
      hash,
    }) as Promise<AgentProposal>,
  /** Asks the model of the space; the answer only preselects a category. */
  askModel: (space: string, transaction: string) =>
    call("POST", `spaces/${space}/inbox/${encodeURIComponent(transaction)}/model`) as Promise<{
      outcome: "suggested" | "none" | "unreachable" | "off";
      category_id?: string;
    }>,
  categorize: (
    space: string,
    operation: string,
    transactions: { transaction_id: string; version: string; category_id: string }[],
  ) => call("POST", `spaces/${space}/inbox`, { operation, transactions }),
  discardImport: (space: string, { id, review }: ImportReview) =>
    call("POST", `spaces/${space}/imports/${id}/deletion`, { review }),
  bookImport: (space: string, { id, review }: ImportReview, operation: string) =>
    call("POST", `spaces/${space}/imports/${id}/booking`, { operation, review }) as Promise<ImportReview>,
  undoImport: (space: string, { id }: ImportReview, operation: string) =>
    call("POST", `spaces/${space}/imports/${id}/undoing`, { operation }) as Promise<ImportReview>,
  originalAddress: (space: string, { id }: Import) => `/api/v1/spaces/${space}/imports/${id}/original`,
  deleteOriginal: (space: string, { id }: Import) =>
    call("POST", `spaces/${space}/imports/${id}/original/deletion`, {}),
  spaceActivity: (space: string, after: string) =>
    call(
      "GET",
      `spaces/${space}/activity?${new URLSearchParams(after ? { after } : {})}`,
    ) as Promise<ActivityPage>,
  ownActivity: (after: string) =>
    call("GET", `activity?${new URLSearchParams(after ? { after } : {})}`) as Promise<ActivityPage>,
  deleteOriginals: (space: string) => call("POST", `spaces/${space}/originals/deletion`, {}),
  budgets: (space: string) => call("GET", `spaces/${space}/budgets`) as Promise<Budget[]>,
  /** One revision of a budget. */
  budget: (space: string, id: string) =>
    call("GET", `spaces/${space}/budgets/${encodeURIComponent(id)}`) as Promise<BudgetRevision>,
  compareBudget: (space: string, id: string, until: string) =>
    call("GET", `spaces/${space}/budgets/${id}/comparison/${until}`) as Promise<Comparison>,
  forecast: (space: string, settings: { today: string; first_month: string; complete: string[] }) =>
    call("POST", `spaces/${space}/forecast`, settings) as Promise<Forecast>,
  /** Copies another revision, if it is not empty. */
  startBudget: (space: string, operation: string, first_month: string, copy_of: string) =>
    call("POST", `spaces/${space}/budgets`, { operation, first_month, copy_of }) as Promise<BudgetRevision>,
  propose: (space: string, settings: ProposalSettings) =>
    call("POST", `spaces/${space}/budget-proposal`, settings) as Promise<
      BudgetProposal & { fingerprint: string }
    >,
  /** A draft of the same period is only replaced if it is given. */
  startProposed: (
    space: string,
    operation: string,
    settings: ProposalSettings,
    fingerprint: string,
    replaces?: BudgetAbout,
  ) =>
    call("POST", `spaces/${space}/budget-proposal/draft`, {
      operation,
      settings,
      fingerprint,
      ...(replaces && { replaces: { id: replaces.id, version: replaces.version } }),
    }) as Promise<BudgetRevision>,
  saveBudget: (space: string, { id, version }: BudgetAbout, lines: BudgetLine[]) =>
    call("PUT", `spaces/${space}/budgets/${id}`, { version, lines }) as Promise<BudgetRevision>,
  discardBudget: (space: string, { id, version }: BudgetAbout) =>
    call("POST", `spaces/${space}/budgets/${id}/deletion`, { version }),
  adoptBudget: (space: string, { id, version }: BudgetAbout, operation: string) =>
    call("POST", `spaces/${space}/budgets/${id}/adoption`, { operation, version }) as Promise<BudgetRevision>,
  recurring: (space: string, today: string) =>
    call("GET", `spaces/${space}/recurring?${new URLSearchParams({ today })}`) as Promise<RecurringOverview>,
  /** The payments are those of a candidate; none if entered by hand. */
  addRecurring: (space: string, operation: string, one: RecurringInput, payments: string[]) =>
    call("POST", `spaces/${space}/recurring`, { operation, payments, ...one }),
  changeRecurring: (space: string, { id, version }: Recurring, one: RecurringInput) =>
    call("PUT", `spaces/${space}/recurring/${id}`, { version, ...one }),
  deleteRecurring: (space: string, { id, version }: Recurring) =>
    call("POST", `spaces/${space}/recurring/${id}/deletion`, { version }),
  unusual: (space: string, today: string) =>
    call("GET", `spaces/${space}/unusual?${new URLSearchParams({ today })}`) as Promise<Unusual>,
  setFine: (space: string, today: string, one: Pick<Finding, "kind" | "subject">, fine: boolean) =>
    call("POST", `spaces/${space}/unusual/fine`, { today, kind: one.kind, subject: one.subject, fine }),
  reserves: (space: string, today: string) =>
    call("GET", `spaces/${space}/reserves?${new URLSearchParams({ today })}`) as Promise<Reserves>,
  transfers: (space: string, today: string) =>
    call("GET", `spaces/${space}/transfers?${new URLSearchParams({ today })}`) as Promise<TransferOverview>,
  addTransfer: (space: string, operation: string, one: TransferInput, payments: string[]) =>
    call("POST", `spaces/${space}/transfers`, { operation, payments, ...one }),
  changeTransfer: (space: string, { id, version }: Transfer, one: TransferInput) =>
    call("PUT", `spaces/${space}/transfers/${id}`, { version, ...one }),
  deleteTransfer: (space: string, { id, version }: Transfer) =>
    call("POST", `spaces/${space}/transfers/${id}/deletion`, { version }),
  setLimit: (space: string, account: string, version: number, amount: string) =>
    call("PUT", `spaces/${space}/accounts/${account}/limit`, { version, amount }),
  balances: (space: string, settings: { today: string; first_month: string; complete: string[] }) =>
    call("POST", `spaces/${space}/balances`, settings) as Promise<Balances>,
  goals: (space: string, today: string) =>
    call("GET", `spaces/${space}/goals?${new URLSearchParams({ today })}`) as Promise<Goals>,
  addGoal: (space: string, operation: string, one: GoalInput) =>
    call("POST", `spaces/${space}/goals`, { operation, ...one }) as Promise<{ id: string }>,
  changeGoal: (space: string, id: string, version: number, one: GoalInput) =>
    call("PUT", `spaces/${space}/goals/${id}`, { version, ...one }),
  deleteGoal: (space: string, id: string, version: number) =>
    call("POST", `spaces/${space}/goals/${id}/deletion`, { version }),
  scenarios: (space: string) => call("GET", `spaces/${space}/scenarios`) as Promise<Scenario[]>,
  addScenario: (space: string, operation: string, one: ScenarioInput) =>
    call("POST", `spaces/${space}/scenarios`, { operation, ...one }) as Promise<{ id: string }>,
  changeScenario: (space: string, id: string, version: number, one: ScenarioInput) =>
    call("PUT", `spaces/${space}/scenarios/${id}`, { version, ...one }),
  deleteScenario: (space: string, id: string, version: number) =>
    call("POST", `spaces/${space}/scenarios/${id}/deletion`, { version }),
  /** Calculates only; the budget year that includes today. */
  compareScenario: (space: string, id: string, today: string) =>
    call("POST", `spaces/${space}/scenarios/${id}/comparison`, {
      today,
      first_month: "",
      complete: [],
    }) as Promise<ScenarioComparison>,
  draftScenario: (space: string, operation: string, id: string, today: string) =>
    call("POST", `spaces/${space}/scenarios/${id}/draft`, {
      operation,
      today,
      first_month: "",
      complete: [],
    }) as Promise<{
      id: string;
    }>,
  /** An empty category means all income and expenses. */
  trend: (space: string, category: string, today: string) =>
    call("GET", `spaces/${space}/trend?${new URLSearchParams({ category, today })}`) as Promise<Trend>,
  keptForecasts: (space: string) => call("GET", `spaces/${space}/kept-forecasts`) as Promise<KeptForecast[]>,
  /** The server calculates it with its own day. */
  keepForecast: (space: string, operation: string, note: string, first_month: string, complete: string[]) =>
    call("POST", `spaces/${space}/kept-forecasts`, { operation, note, first_month, complete }) as Promise<{
      id: string;
    }>,
  checkKept: (space: string, id: string, today: string, complete: string[]) =>
    call("POST", `spaces/${space}/kept-forecasts/${id}/comparison`, {
      today,
      complete,
    }) as Promise<KeptComparison>,
  forgetKept: (space: string, id: string) =>
    call("POST", `spaces/${space}/kept-forecasts/${id}/deletion`, {}),
  signOut: (everywhere: boolean) => call("DELETE", everywhere ? "sessions" : "session"),
  /** Empty days do not restrict. */
  exportTransactions: (space: string, from: string, to: string) =>
    download(`spaces/${space}/transactions/export`, { from, to }),
  exportBudget: (space: string, id: string) => download(`spaces/${space}/budgets/${id}/export`, {}),
};
