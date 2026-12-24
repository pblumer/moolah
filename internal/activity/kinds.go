package activity

import "slices"

// kinds has every action of the audit trail with its possible outcomes. The
// page needs a text for each, which web/test/i18n.test.ts checks, so keep one
// kind in a line. Kinds stay here when the program no longer writes them:
// existing data contains them.
var kinds = map[string][]string{
	"account.changed":            {"success"},
	"account.closed":             {"success"},
	"account.created":            {"success"},
	"account.reopened":           {"success"},
	"administrator.changed":      {"success"},
	"agent.changed":              {"success"},
	"agent.created":              {"success"},
	"agent.refused":              {"denied"},
	"agent.renewed":              {"success"},
	"agent.revoked":              {"success"},
	"agent.scope":                {"denied"},
	"appearance.changed":         {"success"},
	"backup.made":                {"success", "failure"},
	"backup.plan_changed":        {"success"},
	"budget.adopted":             {"success"},
	"budget.discarded":           {"success"},
	"budget.exported":            {"success"},
	"budget.replaced":            {"success"},
	"budget.saved":               {"success"},
	"budget.started":             {"success"},
	"category.starter_added":     {"success"},
	"defaults.changed":           {"success"},
	"entry.corrected":            {"success"},
	"entry.posted":               {"success"},
	"entry.reversed":             {"success"},
	"forecast.forgotten":         {"success"},
	"forecast.kept":              {"success"},
	"goal.added":                 {"success"},
	"goal.changed":               {"success"},
	"goal.deleted":               {"success"},
	"import.booked":              {"success"},
	"import.discarded":           {"success"},
	"import.original_deleted":    {"success"},
	"import.original_downloaded": {"success"},
	"import.original_expired":    {"success"},
	"import.prepared":            {"success"},
	"import.reviewed":            {"success"},
	"import.undone":              {"success"},
	"inbox.categorized":          {"success"},
	"instance.created":           {"success"},
	"instance.restored":          {"success"},
	"invitation.created":         {"success"},
	"invitation.withdrawn":       {"success"},
	"labels.changed":             {"success"},
	"limit.changed":              {"success"},
	"model.asked":                {"success", "failure"},
	"movement.linked":            {"success"},
	"movement.unlinked":          {"success"},
	"person.blocked":             {"success"},
	"person.created":             {"success"},
	"person.owner_created":       {"success"},
	"person.password_changed":    {"success", "denied"},
	"person.password_reset":      {"success"},
	"person.unblocked":           {"success"},
	"proposal.approved":          {"success"},
	"proposal.created":           {"success"},
	"proposal.refused":           {"success"},
	"rate.corrected":             {"success"},
	"rate.deleted":               {"success"},
	"rate.recorded":              {"success"},
	"recurring.added":            {"success"},
	"recurring.changed":          {"success"},
	"recurring.deleted":          {"success"},
	"rule.added":                 {"success"},
	"rule.changed":               {"success"},
	"rule.deleted":               {"success"},
	"rule.ordered":               {"success"},
	"scenario.added":             {"success"},
	"scenario.changed":           {"success"},
	"scenario.deleted":           {"success"},
	"session.all_ended":          {"success"},
	"session.created":            {"success", "denied"},
	"session.ended":              {"success"},
	"settings.changed":           {"success"},
	"space.changed":              {"success"},
	"space.created":              {"success"},
	"space.joined":               {"success"},
	"space.left":                 {"success"},
	"space.member_added":         {"success"}, // until M6.2
	"space.member_removed":       {"success"},
	"space.originals_deleted":    {"success"},
	"space.role_changed":         {"success"},
	"together.changed":           {"success"},
	"transactions.exported":      {"success"},
	"transfer.added":             {"success"},
	"transfer.changed":           {"success"},
	"transfer.deleted":           {"success"},
	"unusual.fine":               {"success"},
	"unusual.unfine":             {"success"},
}

// tools are those of the MCP server. An agent.call.<tool> is written with
// each call; the page has one text for all that are refused or fail.
var tools = []string{
	"categorize_transaction",
	"get_balances",
	"get_budget_comparison",
	"get_forecast",
	"get_month",
	"get_operation",
	"get_version",
	"list_accounts",
	"list_budgets",
	"list_categories",
	"list_recurring",
	"list_spaces",
	"list_unusual",
	"propose_categorization",
	"propose_transaction",
	"record_transaction",
	"reverse_transaction",
	"search_transactions",
}

const call = "agent.call."

func init() {
	for _, tool := range tools {
		kinds[call+tool] = []string{"success", "denied", "failure"}
	}
}

// Known reports whether the pages have a text for this. Nothing else can be
// written to the audit trail.
func Known(action, outcome string) bool { return slices.Contains(kinds[action], outcome) }
