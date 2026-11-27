package cmd

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Dawil/draiver/internal/codebase"
	"github.com/Dawil/draiver/internal/config"
	"github.com/Dawil/draiver/internal/store"
)

// The codebase entity (drv-069): a local repo path plus a stored `cb-` ID. See
// docs/codebases.md. Not the `type: codebase` ledger ticket.

var (
	codebaseJSON  bool
	codebaseAddID string
)

var codebaseCmd = &cobra.Command{
	Use:   "codebase",
	Short: "List, show and rename codebases (a local repo path with a stored cb- ID)",
	Long: "A codebase is a local repo path — the string attempts record as `repo` — with a\n" +
		"draiver-stored ID of the form cb-<slug>. The cb- prefix is reserved: no ticket id\n" +
		"may start with it. Codebases are registered automatically from the repo paths\n" +
		"existing attempts record and the keys of the config's `repos`, and by\n" +
		"`draiver new`/`attempt new` on a new path. See docs/codebases.md.",
}

// codebaseView is one codebase as the read commands print it.
type codebaseView struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Attempts int    `json:"attempts"`
}

// syncCodebases registers every recorded and configured repo path and returns the
// registry plus the per-path attempt counts.
func syncCodebases(root store.Root) (codebase.Registry, map[string]int, error) {
	counts, err := codebase.RecordedPaths(root)
	if err != nil {
		return codebase.Registry{}, nil, err
	}
	paths := make([]string, 0, len(counts))
	for p := range counts {
		paths = append(paths, p)
	}
	// Configured repos are registered too. A config that fails to load just
	// contributes nothing: the read commands should not fail on it.
	if cfg, err := config.Load(""); err == nil {
		for p := range cfg.Repos {
			paths = append(paths, p)
		}
	}
	reg, _, err := codebase.Sync(root, paths)
	return reg, counts, err
}

// registerCodebase registers repo after a `new`/`attempt new`. Best effort: the
// attempt is already written, and the next `codebase ls` would register it anyway,
// so a failure is a warning, not an error.
func registerCodebase(cmd *cobra.Command, root store.Root, repo string) {
	_, added, err := codebase.Sync(root, []string{repo})
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not register codebase for %s: %v\n", repo, err)
		return
	}
	for _, c := range added {
		fmt.Fprintf(cmd.OutOrStdout(), "registered codebase %s for %s\n", c.ID, c.Path)
	}
}

func codebaseViewOf(c codebase.Codebase, counts map[string]int) codebaseView {
	return codebaseView{ID: c.ID, Path: c.Path, Attempts: counts[codebase.NormalizePath(c.Path)]}
}

var codebaseLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List codebases: ID, number of attempts, path",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := resolveRoot()
		if err != nil {
			return err
		}
		reg, counts, err := syncCodebases(root)
		if err != nil {
			return err
		}
		views := make([]codebaseView, 0, len(reg.Codebases))
		for _, c := range reg.Codebases {
			views = append(views, codebaseViewOf(c, counts))
		}
		out := cmd.OutOrStdout()
		if codebaseJSON {
			return writeJSON(out, views)
		}
		if len(views) == 0 {
			fmt.Fprintln(out, "no codebases — none is recorded by an attempt or configured")
			return nil
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tATTEMPTS\tPATH")
		for _, v := range views {
			fmt.Fprintf(tw, "%s\t%d\t%s\n", v.ID, v.Attempts, v.Path)
		}
		return tw.Flush()
	},
}

var codebaseShowCmd = &cobra.Command{
	Use:   "show <id|path>",
	Short: "Show one codebase: ID, path and number of attempts",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := resolveRoot()
		if err != nil {
			return err
		}
		reg, counts, err := syncCodebases(root)
		if err != nil {
			return err
		}
		c, ok := reg.Find(args[0])
		if !ok {
			return fmt.Errorf("codebase %q not found: pass a cb- ID or a repo path from `draiver codebase ls`", args[0])
		}
		v := codebaseViewOf(c, counts)
		if codebaseJSON {
			return writeJSON(cmd.OutOrStdout(), v)
		}
		renderCodebaseShow(cmd.OutOrStdout(), v)
		return nil
	},
}

func renderCodebaseShow(w io.Writer, v codebaseView) {
	fmt.Fprintf(w, "id:       %s\npath:     %s\nattempts: %d\n", v.ID, v.Path, v.Attempts)
}

var codebaseAddCmd = &cobra.Command{
	Use:   "add <path>",
	Short: "Register a codebase for a path (optionally with an explicit --id)",
	Long: "add registers a repo path that no attempt records yet. Without --id the ID is\n" +
		"derived from the directory name. " + codebase.Rule + ".",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := resolveRoot()
		if err != nil {
			return err
		}
		c, err := codebase.Add(root, args[0], codebaseAddID)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "registered codebase %s for %s\n", c.ID, c.Path)
		return nil
	},
}

var codebaseRenameCmd = &cobra.Command{
	Use:   "rename <id|path> <new-id>",
	Short: "Change a codebase's ID (its path is unchanged)",
	Long:  "rename gives a codebase a new ID. " + codebase.Rule + ".",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := resolveRoot()
		if err != nil {
			return err
		}
		// Register first so an auto-registered codebase can be renamed by path
		// before anyone has run `codebase ls`.
		if _, _, err := syncCodebases(root); err != nil {
			return err
		}
		c, err := codebase.Rename(root, args[0], args[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "codebase %s is now %s\n", c.Path, c.ID)
		return nil
	},
}

func init() {
	codebaseLsCmd.Flags().BoolVar(&codebaseJSON, "json", false, "emit JSON: an array of {id, path, attempts}")
	codebaseShowCmd.Flags().BoolVar(&codebaseJSON, "json", false, "emit JSON: {id, path, attempts}")
	codebaseAddCmd.Flags().StringVar(&codebaseAddID, "id", "", "explicit codebase ID (cb-<slug>); default derived from the directory name")
	codebaseCmd.AddCommand(codebaseLsCmd, codebaseShowCmd, codebaseAddCmd, codebaseRenameCmd)
	rootCmd.AddCommand(codebaseCmd)
}
