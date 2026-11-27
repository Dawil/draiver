package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Dawil/draiver/internal/agent/claudecode"
	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/investigation"
	"github.com/Dawil/draiver/internal/ledgermigrate"
	"github.com/Dawil/draiver/internal/metrics"
	"github.com/Dawil/draiver/internal/store"
)

// Investigations (drv-071): attempts on a codebase that produce proposals, not a
// diff. See docs/codebases.md and internal/investigation.

var (
	investigationTitle    string
	investigationSpecFile string
	investigationTool     string
	investigationModel    string
	investigationBase     string
)

var investigationCmd = &cobra.Command{
	Use:   "investigation",
	Short: "Manage a codebase's investigations (attempts that produce proposals, not a diff)",
	Long: "An investigation turns a codebase's history (session logs, escalations, review\n" +
		"feedback, metrics) into proposals for in-repo interventions. It is an attempt\n" +
		"on the codebase, addressed <codebase-id>@<n>, with its own hash-chained log.\n" +
		"Nothing starts one automatically. See docs/codebases.md.",
}

var investigationNewCmd = &cobra.Command{
	Use:   "new <codebase-id|path>",
	Short: "Create the next investigation on a codebase, <codebase-id>@<n>",
	Long: "Create the next investigation on a codebase: <codebase-id>@1, then @2, …\n" +
		"Its creation event records the optional framing (--title, --spec) and a\n" +
		"snapshot of the codebase's metrics at that moment (the stored `draiver\n" +
		"metrics --codebase` aggregate; the full report is the event's artefact).\n" +
		"A path that is not yet a codebase is registered. Run it with `draiver ctl\n" +
		"start <codebase-id>@<n>` and talk to it with `draiver fork`.",
	Args: cobra.ExactArgs(1),
	RunE: runInvestigationNew,
}

func runInvestigationNew(cmd *cobra.Command, args []string) error {
	root, err := resolveRoot()
	if err != nil {
		return err
	}
	var spec string
	if investigationSpecFile != "" {
		data, err := os.ReadFile(investigationSpecFile)
		if err != nil {
			return fmt.Errorf("read spec: %w", err)
		}
		spec = string(data)
	}
	cb, err := resolveInvestigationCodebase(cmd, root, args[0])
	if err != nil {
		return err
	}
	base, err := resolveBase(cmd.Context(), cb.Path, investigationBase)
	if err != nil {
		return err
	}
	c, err := investigation.Create(root, investigation.New{
		Codebase: cb, Title: investigationTitle, Spec: spec,
		Tool: investigationTool, Model: investigationModel, Base: base,
		Actor: resolveActor(), Snapshot: codebaseSnapshot(root, cb),
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "created investigation %s (attempt %s, codebase %s)\n", c.Address(), c.Attempt, cb.Path)
	return nil
}

// resolveInvestigationCodebase finds the codebase an investigation targets. Every
// recorded repo path is registered first, as `codebase ls` does, so IDs stay
// deterministic. A cb- argument must name a registered codebase; anything else is
// a path, registered if it is new (like `attempt new --repo`).
func resolveInvestigationCodebase(cmd *cobra.Command, root store.Root, arg string) (codebase.Codebase, error) {
	reg, _, err := syncCodebases(root)
	if err != nil {
		return codebase.Codebase{}, err
	}
	if c, ok := reg.Find(arg); ok {
		return c, nil
	}
	if strings.HasPrefix(arg, codebase.Prefix) {
		return codebase.Codebase{}, fmt.Errorf("codebase %q not found: `draiver codebase ls` lists the registered codebases", arg)
	}
	registerCodebase(cmd, root, arg)
	reg, err = codebase.Load(root)
	if err != nil {
		return codebase.Codebase{}, err
	}
	if c, ok := reg.Find(arg); ok {
		return c, nil
	}
	return codebase.Codebase{}, fmt.Errorf("could not register a codebase for %q", arg)
}

// codebaseSnapshot is what an investigation records of its codebase at creation:
// the stored `draiver metrics --codebase` report (never computed here, so creation
// stays cheap and read-only) and the touch rate, which drv-070 has not shipped yet.
// A failure is recorded in the snapshot rather than refusing the investigation.
func codebaseSnapshot(root store.Root, c codebase.Codebase) investigation.Snapshot {
	s := investigation.Snapshot{Taken: time.Now().UTC().Truncate(time.Second), TouchRateNote: investigation.TouchRateUnavailable}
	s.Codebase.ID, s.Codebase.Path = c.ID, c.Path
	rep, err := codebaseMetricsReport(root, c.Path)
	if err != nil {
		s.MetricsError = err.Error()
		return s
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		s.MetricsError = err.Error()
		return s
	}
	s.Metrics = raw
	s.Summary = snapshotSummary(rep)
	return s
}

// codebaseMetricsReport is `draiver metrics --codebase path --stored --json`.
func codebaseMetricsReport(root store.Root, path string) (codebaseReport, error) {
	cb, err := metrics.ResolveCodebase(path)
	if err != nil {
		return codebaseReport{}, err
	}
	refs, err := metrics.SelectCodebase(root, cb, time.Time{})
	if err != nil {
		return codebaseReport{}, err
	}
	rep := codebaseReport{Target: cb, Mode: metrics.ModeStored, MetricsVersion: metrics.Version, Rows: []metrics.Row{}}
	opts := metrics.Options{Mode: metrics.ModeStored, Normalize: claudecode.Normalize}
	for _, r := range refs {
		row, err := metrics.Build(root, r.Ticket, r.Attempt, opts)
		if err != nil {
			return codebaseReport{}, fmt.Errorf("%s@%s: %w", r.Ticket, r.Attempt, err)
		}
		if row.Running() {
			rep.ExcludedRunning++
			continue
		}
		rep.Rows = append(rep.Rows, row)
	}
	rep.Aggregate = aggregateOf(cb, rep.Rows)
	rep.Total = len(rep.Rows)
	return rep, nil
}

// snapshotSummary is the one-line reading of a codebase report for the creation
// event body.
func snapshotSummary(rep codebaseReport) string {
	withMetrics := 0
	for _, g := range rep.Aggregate.Groups {
		withMetrics += g.WithMetrics
	}
	parts := []string{
		fmt.Sprintf("%d finished attempt(s) on the codebase, %d with stored metrics, across %d model group(s)", rep.Total, withMetrics, len(rep.Aggregate.Groups)),
	}
	if rep.ExcludedRunning > 0 {
		parts = append(parts, fmt.Sprintf("%d running excluded", rep.ExcludedRunning))
	}
	if rep.Aggregate.ExcludedStale > 0 {
		parts = append(parts, fmt.Sprintf("%d stale excluded", rep.Aggregate.ExcludedStale))
	}
	if n := len(rep.Aggregate.UnreadDocs); n > 0 {
		parts = append(parts, fmt.Sprintf("%d doc(s) no attempt read", n))
	}
	if n := len(rep.Aggregate.Inventions); n > 0 {
		parts = append(parts, fmt.Sprintf("%d invention(s)", n))
	}
	return strings.Join(parts, "; ")
}

var migrateLedgersDryRun bool

var investigationMigrateLedgersCmd = &cobra.Command{
	Use:   "migrate-ledgers",
	Short: "Turn each retired `type: codebase` ledger into an investigation, then archive the ledger",
	Long: "The belief store is retired (drv-075). For each `type: codebase` ledger this\n" +
		"collects its live beliefs (superseded facts excluded), creates one investigation\n" +
		"on the ledger's codebase whose framing lists them, notes the investigation on\n" +
		"the ledger and archives the ledger (its log is kept). The investigations are\n" +
		"created, not started. Running it again does nothing new.",
	Args: cobra.NoArgs,
	RunE: runMigrateLedgers,
}

func runMigrateLedgers(cmd *cobra.Command, _ []string) error {
	root, err := resolveRoot()
	if err != nil {
		return err
	}
	actor, err := resolveWriteActor()
	if err != nil {
		return err
	}
	results, err := ledgermigrate.Run(root, ledgermigrate.Options{
		Actor:  actor,
		DryRun: migrateLedgersDryRun,
		Codebase: func(repo string) (codebase.Codebase, error) {
			return resolveInvestigationCodebase(cmd, root, repo)
		},
		Base: func(repo string) string {
			b, err := resolveBase(cmd.Context(), repo, "")
			if err != nil {
				return "" // a detached HEAD: the worktree can be cut when the investigation starts
			}
			return b
		},
		Snapshot: func(c codebase.Codebase) investigation.Snapshot { return codebaseSnapshot(root, c) },
	})
	out := cmd.OutOrStdout()
	created := 0
	for _, r := range results {
		switch {
		case r.Skipped != "":
			fmt.Fprintf(out, "skipped %s: %s\n", r.Ledger, r.Skipped)
		case r.AlreadyMigrated:
			fmt.Fprintf(out, "already migrated %s → %s", r.Ledger, r.Investigation)
			if len(r.Archived) > 0 {
				fmt.Fprintf(out, " (archived %s)", strings.Join(r.Archived, ", "))
			}
			fmt.Fprintln(out)
		case migrateLedgersDryRun:
			fmt.Fprintf(out, "would migrate %s: %d live belief(s) → a new investigation on %s\n", r.Ledger, len(r.Beliefs), r.Codebase)
		default:
			created++
			fmt.Fprintf(out, "migrated %s: %d live belief(s) → investigation %s; archived %s\n",
				r.Ledger, len(r.Beliefs), r.Investigation, strings.Join(r.Archived, ", "))
		}
	}
	if err != nil {
		return err
	}
	switch {
	case len(results) == 0:
		fmt.Fprintln(out, "no codebase ledgers to migrate")
	case !migrateLedgersDryRun:
		fmt.Fprintf(out, "%d investigation(s) created; none started (run one with `draiver ctl start <codebase-id>@<n>`)\n", created)
	}
	return nil
}

func init() {
	investigationMigrateLedgersCmd.Flags().BoolVar(&migrateLedgersDryRun, "dry-run", false, "report what would be migrated without creating investigations or archiving ledgers")
	investigationCmd.AddCommand(investigationMigrateLedgersCmd)
	f := investigationNewCmd.Flags()
	f.StringVar(&investigationTitle, "title", "", "optional framing: the question or focus for this investigation, one line")
	f.StringVar(&investigationSpecFile, "spec", "", "optional framing: a file whose contents are recorded as the investigation's longer brief")
	f.StringVar(&investigationTool, "tool", "", "coding-agent tool (e.g. claude-code)")
	f.StringVar(&investigationModel, "model", "", "model (e.g. opus-4.8)")
	f.StringVar(&investigationBase, "base", "", "branch the investigation's throwaway worktree is cut from (default: the repo's current branch)")
	investigationCmd.AddCommand(investigationNewCmd)
	rootCmd.AddCommand(investigationCmd)
}
