package cmd

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aeon022/budgetctl/internal/config"
	"github.com/aeon022/budgetctl/internal/store"
	"github.com/spf13/cobra"
)

// ponytail: PDF export isn't implemented — no PDF dependency in go.mod, and
// hand-rolling a real PDF isn't a few lines of code. Add a PDF library (e.g.
// gofpdf) if a tax-report PDF is actually requested; CSV/JSON cover the data
// for now and both round-trip cleanly into a spreadsheet or accountant tool.

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export transactions to CSV or JSON (for tax reporting); --summary for category totals",
	RunE: func(cmd *cobra.Command, args []string) error {
		year, _ := cmd.Flags().GetInt("year")
		format, _ := cmd.Flags().GetString("format")
		output, _ := cmd.Flags().GetString("output")
		summary, _ := cmd.Flags().GetBool("summary")

		if year == 0 {
			year = time.Now().Year()
		}

		s, err := store.New(config.DBPath(), config.Shared())
		if err != nil {
			return err
		}
		defer s.Close()

		var txs []struct {
			Date        string
			Description string
			Amount      string
			Category    string
			Account     string
		}

		type catTotal struct {
			Category string  `json:"category"`
			Total    float64 `json:"total"`
			Count    int     `json:"count"`
		}
		totals := make(map[string]*catTotal)

		ctx := context.Background()
		for m := 1; m <= 12; m++ {
			month := fmt.Sprintf("%04d-%02d", year, m)
			batch, err := s.List(ctx, store.Filter{Month: month})
			if err != nil {
				return err
			}
			for _, t := range batch {
				txs = append(txs, struct {
					Date, Description, Amount, Category, Account string
				}{
					Date:        t.Date.Format("2006-01-02"),
					Description: t.Description,
					Amount:      fmt.Sprintf("%.2f", t.Amount),
					Category:    t.Category,
					Account:     t.Account,
				})
				ct, ok := totals[t.Category]
				if !ok {
					ct = &catTotal{Category: t.Category}
					totals[t.Category] = ct
				}
				ct.Total += t.Amount
				ct.Count++
			}
		}

		w := os.Stdout
		if output != "" {
			f, err := os.OpenFile(output, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return fmt.Errorf("create output file: %w", err)
			}
			defer f.Close()
			w = f
		}

		if summary {
			// Same ordering as `budgetctl summary`: ascending by total, so the
			// biggest expenses (most negative) sort to the top and income sits
			// at the bottom.
			rows := make([]*catTotal, 0, len(totals))
			for _, ct := range totals {
				rows = append(rows, ct)
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].Total < rows[j].Total })

			switch format {
			case "json":
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(rows)
			default: // csv
				cw := csv.NewWriter(w)
				_ = cw.Write([]string{"category", "total", "count"})
				for _, ct := range rows {
					cat := ct.Category
					if cat == "" {
						cat = "(uncategorized)"
					}
					_ = cw.Write([]string{safeCell(cat), fmt.Sprintf("%.2f", ct.Total), fmt.Sprintf("%d", ct.Count)})
				}
				cw.Flush()
				if output != "" {
					fmt.Fprintf(os.Stderr, "Exported %d categories → %s\n", len(rows), output)
				}
				return cw.Error()
			}
		}

		switch format {
		case "json":
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			return enc.Encode(txs)
		default: // csv
			cw := csv.NewWriter(w)
			_ = cw.Write([]string{"date", "description", "amount", "category", "account"})
			for _, t := range txs {
				_ = cw.Write([]string{t.Date, safeCell(t.Description), t.Amount, safeCell(t.Category), safeCell(t.Account)})
			}
			cw.Flush()
			if output != "" {
				fmt.Fprintf(os.Stderr, "Exported %d transactions → %s\n", len(txs), output)
			}
			return cw.Error()
		}
	},
}

func init() {
	rootCmd.AddCommand(exportCmd)
	exportCmd.Flags().Int("year", 0, "Year to export (default: current year)")
	exportCmd.Flags().String("format", "csv", "Output format: csv | json")
	exportCmd.Flags().StringP("output", "o", "", "Output file (default: stdout)")
	exportCmd.Flags().Bool("summary", false, "Output year totals per category instead of raw transactions")
}

// safeCell stops spreadsheet formulas: booking texts are written by whoever sent the money.
func safeCell(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ").Replace(s)
	if t := strings.TrimLeft(s, " \u00a0\u202f"); t != "" && strings.ContainsRune("=+-@\t|%", rune(t[0])) {
		return "'" + s
	}
	return s
}
