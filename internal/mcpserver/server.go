package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aeon022/budgetctl/internal/budget"
	"github.com/aeon022/budgetctl/internal/config"
	"github.com/aeon022/budgetctl/internal/models"
	"github.com/aeon022/budgetctl/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func Serve() error {
	s := server.NewMCPServer("budgetctl", "0.1.0",
		server.WithToolCapabilities(true),
	)
	s.AddTool(toolList(), handleList)
	s.AddTool(toolSummary(), handleSummary)
	s.AddTool(toolBalances(), handleBalances)
	s.AddTool(toolImport(), handleImport)
	s.AddTool(toolAddTx(), handleAddTx)
	s.AddTool(toolDeleteTx(), confirmed(handleDeleteTx))
	s.AddTool(toolTag(), handleTag)
	s.AddTool(toolApplyRules(), handleApplyRules)
	s.AddTool(toolListGoals(), handleListGoals)
	s.AddTool(toolSetGoal(), handleSetGoal)
	s.AddTool(toolDeleteGoal(), confirmed(handleDeleteGoal))
	s.AddTool(toolDetectRecurring(), handleDetectRecurring)
	return server.ServeStdio(s)
}

func toolList() mcp.Tool {
	return mcp.NewTool("list_transactions",
		mcp.WithDescription("List transactions from the local database. Filter by month, category, or search term. Returns date, amount, category, description."),
		mcp.WithString("month", mcp.Description("Filter by month (YYYY-MM, default: current month)")),
		mcp.WithString("category", mcp.Description("Filter by category")),
		mcp.WithString("query", mcp.Description("Search in description")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 50)")),
	)
}

func toolSummary() mcp.Tool {
	return mcp.NewTool("budget_summary",
		mcp.WithDescription("Monthly income/expense summary with category breakdown. Great for AI analysis of spending patterns."),
		mcp.WithString("month", mcp.Description("Month (YYYY-MM, default: current month)")),
		mcp.WithString("account", mcp.Description("Filter to one account (e.g. \"N26\"), default: all accounts combined")),
	)
}

func toolAddTx() mcp.Tool {
	return mcp.NewTool("add_transaction",
		mcp.WithDescription("Add a manual income or expense entry. Negative amount = expense, positive = income. Use this when the user mentions a purchase, bill, or income that is not in a bank export."),
		mcp.WithString("description", mcp.Required(), mcp.Description("What the money was for, e.g. 'Coffee at Balthasar'")),
		mcp.WithNumber("amount", mcp.Required(), mcp.Description("Amount in EUR; negative for expenses (e.g. -4.5), positive for income")),
		mcp.WithString("date", mcp.Description("Date YYYY-MM-DD (default: today)")),
		mcp.WithString("category", mcp.Description("Category, e.g. groceries, dining, income")),
	)
}

func toolDeleteTx() mcp.Tool {
	return mcp.NewTool("delete_transaction",
		confirmParam,
		mcp.WithDescription("Delete a transaction by its ID (as returned by list_transactions)."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Transaction ID")),
	)
}

func toolImport() mcp.Tool {
	return mcp.NewTool("import_transactions",
		mcp.WithDescription("Import transactions from a bank CSV file. Supports N26, ING, DKB, and generic CSV formats."),
		mcp.WithString("path", mcp.Required(), mcp.Description("Absolute path to the CSV file")),
		mcp.WithString("account", mcp.Description("Account name override")),
	)
}

func toolTag() mcp.Tool {
	return mcp.NewTool("tag_transactions",
		mcp.WithDescription("Create a category rule: any transaction description matching the pattern will get the given category. Apply to existing transactions with apply=true."),
		mcp.WithString("pattern", mcp.Required(), mcp.Description("Substring to match in description (case-insensitive)")),
		mcp.WithString("category", mcp.Required(), mcp.Description("Category name to assign")),
		mcp.WithBoolean("apply", mcp.Description("Also apply all rules to existing transactions (overwrites their categories; needs confirm=true)")),
		mcp.WithBoolean("confirm", mcp.Description("Only after the user approved overwriting categories")),
	)
}

func toolApplyRules() mcp.Tool {
	return mcp.NewTool("apply_category_rules",
		mcp.WithDescription("Re-apply all saved category rules to all transactions. Overwrites existing categories, including manual ones."),
		mcp.WithBoolean("confirm", mcp.Required(), mcp.Description("Must be true. Only after the user approved it.")),
	)
}

// ── Handlers ──────────────────────────────────────────────────────────────────

func handleList(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	month := req.GetString("month", "")
	category := req.GetString("category", "")
	query := req.GetString("query", "")
	limit := int(req.GetFloat("limit", 50))
	if month == "" {
		month = time.Now().Format("2006-01")
	}

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()

	txs, err := s.List(context.Background(), store.Filter{
		Month:    month,
		Category: category,
		Query:    query,
		Limit:    limit,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(txs) == 0 {
		return mcp.NewToolResultText("No transactions found. Import a CSV file first."), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%d transactions (%s):\n\n", len(txs), month))
	for _, t := range txs {
		cat := t.Category
		if cat == "" {
			cat = "(uncategorized)"
		}
		b.WriteString(fmt.Sprintf("%s  %+8.2f€  %-18s  %s\n",
			t.Date.Format("2006-01-02"), t.Amount, cat, t.Description))
	}
	return mcp.NewToolResultText(b.String()), nil
}

func handleSummary(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	month := req.GetString("month", "")
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	account := req.GetString("account", "")

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()

	sum, err := s.Summary(context.Background(), month, account)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var b strings.Builder
	if account != "" {
		b.WriteString(fmt.Sprintf("Budget summary for %s (account: %s):\n\n", month, account))
	} else {
		b.WriteString(fmt.Sprintf("Budget summary for %s:\n\n", month))
	}
	b.WriteString(fmt.Sprintf("Income:   %+.2f €\n", sum.Income))
	b.WriteString(fmt.Sprintf("Expenses: %+.2f €\n", sum.Expenses))
	b.WriteString(fmt.Sprintf("Net:      %+.2f €\n\n", sum.Net))
	b.WriteString("By category:\n")

	type kv struct {
		k string
		v float64
	}
	var sorted []kv
	for k, v := range sum.ByCategory {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].v < sorted[j].v })
	for _, item := range sorted {
		cat := item.k
		if cat == "" {
			cat = "(uncategorized)"
		}
		b.WriteString(fmt.Sprintf("  %-22s %+.2f €\n", cat, item.v))
	}
	return mcp.NewToolResultText(b.String()), nil
}

func handleAddTx(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	desc := req.GetString("description", "")
	amount := req.GetFloat("amount", 0)
	dateStr := req.GetString("date", "")
	category := req.GetString("category", "")
	if desc == "" {
		return mcp.NewToolResultError("description is required"), nil
	}
	if amount == 0 {
		return mcp.NewToolResultError("amount must be non-zero (negative = expense, positive = income)"), nil
	}

	date := time.Now()
	if dateStr != "" {
		var err error
		date, err = time.Parse("2006-01-02", dateStr)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid date %q (use YYYY-MM-DD)", dateStr)), nil
		}
	}

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	ctx := context.Background()

	if category == "" {
		rules, _ := s.ListRules(ctx)
		category = budget.Categorize(desc, rules)
	}

	t := &models.Transaction{
		ID:          fmt.Sprintf("manual-%d", time.Now().UnixNano()),
		Date:        date,
		Description: desc,
		Amount:      amount,
		Category:    category,
		Account:     "manual",
		Source:      "mcp",
	}
	if err := s.Upsert(ctx, t); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	budget.LogAdded()
	return mcp.NewToolResultText(fmt.Sprintf("Added: %s %+.2f€ on %s (id: %s, category: %s)",
		desc, amount, date.Format("2006-01-02"), t.ID, orDash(category))), nil
}

func handleDeleteTx(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id := req.GetString("id", "")
	if id == "" {
		return mcp.NewToolResultError("id is required"), nil
	}
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	if err := s.Delete(context.Background(), id); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText("Deleted transaction " + id), nil
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func handleImport(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path := req.GetString("path", "")
	account := req.GetString("account", "")
	if path == "" {
		return mcp.NewToolResultError("path is required"), nil
	}

	if err := checkImportFile(path); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	txs, err := budget.Import(path)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	ctx := context.Background()
	rules, _ := s.ListRules(ctx)

	imported := 0
	for i := range txs {
		if account != "" {
			txs[i].Account = account
		}
		if txs[i].Category == "" {
			txs[i].Category = budget.Categorize(txs[i].Payee+" "+txs[i].Description, rules)
		}
		if s.Upsert(ctx, &txs[i]) == nil {
			imported++
		}
	}
	budget.LogImported(imported)
	return mcp.NewToolResultText(fmt.Sprintf("Imported %d transactions from %s", len(txs), path)), nil
}

func handleTag(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pattern := req.GetString("pattern", "")
	category := req.GetString("category", "")
	apply := req.GetBool("apply", false)
	if apply && !req.GetBool("confirm", false) {
		return mcp.NewToolResultError("apply=true overwrites categories: ask the user, then set confirm=true"), nil
	}

	if pattern == "" || category == "" {
		return mcp.NewToolResultError("pattern and category are required"), nil
	}

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	ctx := context.Background()

	if err := s.SaveRule(ctx, pattern, category); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	result := fmt.Sprintf("Saved rule: %q → %s", pattern, category)
	if apply {
		n, _ := s.ApplyRules(ctx)
		result += fmt.Sprintf("\nApplied to %d transactions", n)
	}
	return mcp.NewToolResultText(result), nil
}

func toolListGoals() mcp.Tool {
	return mcp.NewTool("list_budget_goals",
		mcp.WithDescription("List all budget goals with current-month spending progress. Shows spent vs. budget and remaining amount."),
		mcp.WithString("month", mcp.Description("Month for spend comparison (YYYY-MM, default: current)")),
	)
}

func toolSetGoal() mcp.Tool {
	return mcp.NewTool("set_budget_goal",
		mcp.WithDescription("Set or update a monthly spending limit for a category."),
		mcp.WithString("category", mcp.Required(), mcp.Description("Category name (must match category in transactions)")),
		mcp.WithNumber("monthly", mcp.Required(), mcp.Description("Monthly budget limit in euros (positive number)")),
	)
}

func toolDeleteGoal() mcp.Tool {
	return mcp.NewTool("delete_budget_goal",
		confirmParam,
		mcp.WithDescription("Remove a budget goal for a category."),
		mcp.WithString("category", mcp.Required(), mcp.Description("Category name")),
	)
}

func handleListGoals(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	month := req.GetString("month", "")
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()

	statuses, err := s.GoalStatuses(context.Background(), month)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(statuses) == 0 {
		return mcp.NewToolResultText("No budget goals set."), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Budget goals for %s:\n\n", month))
	for _, gs := range statuses {
		status := "ok"
		if gs.Percent >= 100 {
			status = "OVER BUDGET"
		} else if gs.Percent >= 80 {
			status = "warning"
		}
		b.WriteString(fmt.Sprintf("%-20s  spent %.2f / %.2f €  (%.0f%%)  [%s]\n",
			gs.Category, gs.Spent, gs.Monthly, gs.Percent, status))
	}
	return mcp.NewToolResultText(b.String()), nil
}

func handleSetGoal(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	category := req.GetString("category", "")
	monthly := req.GetFloat("monthly", 0)
	if category == "" || monthly <= 0 {
		return mcp.NewToolResultError("category and positive monthly amount are required"), nil
	}
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	if err := s.SaveGoal(context.Background(), category, monthly); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Goal set: %s = %.2f €/month", category, monthly)), nil
}

func handleDeleteGoal(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	category := req.GetString("category", "")
	if category == "" {
		return mcp.NewToolResultError("category is required"), nil
	}
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	if err := s.DeleteGoal(context.Background(), category); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Goal deleted: %s", category)), nil
}

func toolDetectRecurring() mcp.Tool {
	return mcp.NewTool("detect_recurring_payments",
		mcp.WithDescription("Scan all transactions for recurring payment patterns (subscriptions, rent, utilities). Returns detected patterns with frequency, typical amount, and last seen date."),
	)
}

func handleDetectRecurring(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if !config.IsPro() {
		return mcp.NewToolResultText(config.ProFeatureMessage("Recurring-payment detection")), nil
	}

	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()

	txs, err := s.List(context.Background(), store.Filter{})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	patterns := budget.DetectRecurring(txs)
	if len(patterns) == 0 {
		return mcp.NewToolResultText("No recurring patterns detected."), nil
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("Detected %d recurring payments:\n\n", len(patterns)))
	for _, p := range patterns {
		cat := p.Category
		if cat == "" {
			cat = "(uncategorized)"
		}
		b.WriteString(fmt.Sprintf("%-30s  %.2f €/%-8s  %-18s  last: %s  seen %dx\n",
			config.Truncate(p.Description, 30), p.Amount, p.Frequency, cat,
			p.LastSeen.Format("2006-01-02"), p.Count))
	}
	return mcp.NewToolResultText(b.String()), nil
}

func handleApplyRules(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if !req.GetBool("confirm", false) {
		return mcp.NewToolResultError("this overwrites categories: ask the user, then set confirm=true"), nil
	}
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	n, err := s.ApplyRules(context.Background())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(fmt.Sprintf("Applied rules to %d transactions", n)), nil
}

// checkImportFile keeps import_transactions from being used to read arbitrary files (parse errors can
// echo content): only a regular CSV/TSV/TXT file of reasonable size.
func checkImportFile(path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv", ".tsv", ".txt":
	default:
		return fmt.Errorf("refusing to import %q: only .csv, .tsv or .txt files", filepath.Base(path))
	}
	if err := inImportDir(path); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cannot read %q", filepath.Base(path))
	}
	if !fi.Mode().IsRegular() || fi.Size() > 20<<20 {
		return fmt.Errorf("refusing to import %q: not a regular file or larger than 20 MB", filepath.Base(path))
	}
	return nil
}

func toolBalances() mcp.Tool {
	return mcp.NewTool("balances",
		mcp.WithDescription("Account balances. Only accounts with an opening balance set by the user (from a bank statement) have one; the others are listed as missing and never estimated."),
	)
}

func handleBalances(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s, err := store.New(config.DBPath(), config.Shared())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer s.Close()
	bs, err := s.Balances(context.Background())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(bs) == 0 {
		return mcp.NewToolResultText("No accounts yet — import a bank CSV first."), nil
	}
	var b strings.Builder
	var total float64
	missing := 0
	for _, a := range bs {
		if !a.Anchored {
			missing++
			fmt.Fprintf(&b, "%s: no opening balance (the user can set one with: budgetctl balance set ACCOUNT AMOUNT --as-of DATE)\n", a.Account)
			continue
		}
		total += a.Balance
		fmt.Fprintf(&b, "%s: %.2f € (anchor %.2f on %s, %d bookings since)\n", a.Account, a.Balance, a.Anchor, a.AsOf, a.Since)
	}
	fmt.Fprintf(&b, "Total (accounts with a balance): %.2f €", total)
	if missing > 0 {
		fmt.Fprintf(&b, " — %d account(s) without opening balance not counted", missing)
	}
	return mcp.NewToolResultText(b.String()), nil
}

// inImportDir keeps an agent from reading arbitrary files: bank exports live in
// the usual download folders. BUDGETCTL_MCP_DIRS (colon-separated) adds more.
func inImportDir(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("cannot read %q", filepath.Base(path))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var roots []string
	for _, r := range []string{"Desktop", "Documents", "Downloads", "Library/Mobile Documents", "Library/CloudStorage"} {
		roots = append(roots, filepath.Join(home, r))
	}
	roots = append(roots, filepath.SplitList(os.Getenv("BUDGETCTL_MCP_DIRS"))...)
	for _, root := range roots {
		if strings.HasPrefix(root, "~/") {
			root = filepath.Join(home, root[2:])
		}
		if !filepath.IsAbs(root) {
			continue
		}
		if r, err := filepath.EvalSymlinks(root); err == nil {
			root = r
		}
		// the macOS disk ignores case
		rel, err := filepath.Rel(strings.ToLower(root), strings.ToLower(real))
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			continue
		}
		return nil
	}
	return fmt.Errorf("refusing to import %q: only from Desktop, Documents, Downloads or a cloud folder (more via BUDGETCTL_MCP_DIRS)", filepath.Base(path))
}
