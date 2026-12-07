package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/colab"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

// The Colab server list, managed from the shell. It mirrors what /connect does
// in the TUI, because some people would rather type the URL once than paste it
// into a dialog.

var modelCmd = &cobra.Command{
	Use:     "model",
	Aliases: []string{"models-colab", "servers"},
	Short:   "Manage the Colab model servers crush-colab talks to",
	Long: `Manage the Colab model servers crush-colab talks to.

A server is a Google Colab notebook running llama.cpp and published through a
Cloudflare tunnel, e.g. https://something.trycloudflare.com. Add up to ten of
them; the model name, context window, vision support and reasoning levels are
detected from the tunnel itself.

The list lives in a plain text file you can edit by hand: see 'crush-colab
model path'.`,
	Example: `# See what is configured, and whether it answers
crush-colab model list

# Add a tunnel URL (the model name is detected)
crush-colab model add https://example-words-here.trycloudflare.com

# Remove one server, or every server that is not answering
crush-colab model rm https://example-words-here.trycloudflare.com
crush-colab model rm --noconnect

# Open the list in your editor
crush-colab model edit`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return modelList(cmd, false, false)
	},
}

var modelListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "show", "status"},
	Short:   "List configured servers and whether they are reachable",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		noProbe, _ := cmd.Flags().GetBool("no-probe")
		asJSON, _ := cmd.Flags().GetBool("json")
		return modelList(cmd, noProbe, asJSON)
	},
}

var modelAddCmd = &cobra.Command{
	Use:   "add <url> [model-id]",
	Short: "Add a Colab tunnel URL to the server list",
	Long: `Add a Colab tunnel URL to the server list.

The model id is detected by asking the tunnel, so the second argument is only
needed when a server reports something unhelpful.`,
	Args: cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		file, err := colab.Load()
		if err != nil {
			return err
		}
		url := strings.TrimSpace(args[0])
		if why := colab.Implausible(url); why != "" {
			return fmt.Errorf("cannot use that URL: %s", why)
		}
		_, existed := file.Find(url)
		slot, err := file.Add(url)
		if err != nil {
			return err
		}
		if len(args) > 1 {
			if err := file.SetModel(fmt.Sprint(slot), strings.TrimSpace(args[1])); err != nil {
				return err
			}
		}
		if err := file.Save(); err != nil {
			return err
		}

		name, _ := cmd.Flags().GetString("name")
		if name != "" {
			if err := setServerName(file, slot, name); err != nil {
				return err
			}
		}

		noProbe, _ := cmd.Flags().GetBool("no-probe")
		detected := ""
		reachable := false
		if !noProbe && len(args) == 1 {
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			prober := colab.ProberFor()
			server, ok := file.Find(fmt.Sprint(slot))
			if ok {
				ep := prober.Probe(ctx, server)
				reachable = ep.Reachable
				detected = ep.ModelID
				if ep.Reachable && detected != "" && detected != "colab-model" {
					if err := file.SetModel(fmt.Sprint(slot), detected); err == nil {
						_ = file.Save()
					}
				}
				if !ep.Reachable {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s did not answer: %s\n", url, ep.Err)
				}
			}
		}

		verb := "added server"
		if existed {
			verb = "server"
		}
		switch {
		case detected != "":
			fmt.Fprintf(cmd.OutOrStdout(), "%s %d · %s (%s)\n", verb, slot, url, detected)
		case reachable:
			fmt.Fprintf(cmd.OutOrStdout(), "%s %d · %s\n", verb, slot, url)
		default:
			fmt.Fprintf(cmd.OutOrStdout(), "%s %d · %s (model not detected; it will be picked up when the tunnel answers)\n", verb, slot, url)
		}
		return nil
	},
}

var modelRmCmd = &cobra.Command{
	Use:     "rm [target]",
	Aliases: []string{"remove", "delete"},
	Short:   "Remove a server, all servers, or every server that is not answering",
	Long: `Remove a server from the list.

The target may be a URL, a host, a model name, a label, or the number shown by
'crush-colab model list'. With --all every server is removed; with --noconnect
only the servers that do not answer within --wait are.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		file, err := colab.Load()
		if err != nil {
			return err
		}
		all, _ := cmd.Flags().GetBool("all")
		noConnect, _ := cmd.Flags().GetBool("noconnect")

		switch {
		case all:
			n := file.RemoveAll()
			if err := file.Save(); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %d server(s)\n", n)
			return nil
		case noConnect:
			wait, _ := cmd.Flags().GetDuration("wait")
			removed, err := removeUnreachable(cmd, file, wait)
			if err != nil {
				return err
			}
			if len(removed) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "every configured server answered within %s\n", wait)
				return nil
			}
			for _, s := range removed {
				fmt.Fprintf(cmd.OutOrStdout(), "removed %s (%s)\n", s.URL, s.Label())
			}
			return nil
		case len(args) == 1:
			s, err := file.Remove(args[0])
			if err != nil {
				return err
			}
			if err := file.Save(); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed server %d · %s\n", s.Slot, s.URL)
			return nil
		default:
			return fmt.Errorf("give a target, or pass --all or --noconnect")
		}
	},
}

var modelEditCmd = &cobra.Command{
	Use:   "edit",
	Short: "Open the server list in your editor",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		file, err := colab.Load()
		if err != nil {
			return err
		}
		if err := file.Ensure(); err != nil {
			return err
		}
		editor := firstEnv("VISUAL", "EDITOR")
		if editor == "" {
			for _, candidate := range []string{"nvim", "vim", "nano", "micro", "vi"} {
				if _, err := exec.LookPath(candidate); err == nil {
					editor = candidate
					break
				}
			}
		}
		if editor == "" {
			return fmt.Errorf("no editor found; set $EDITOR or edit %s", file.Path())
		}
		// $EDITOR may carry arguments ("code --wait", "vim -u NONE").
		parts := strings.Fields(editor)
		args := append(parts[1:], file.Path())
		c := exec.CommandContext(cmd.Context(), parts[0], args...) //nolint:gosec
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		return c.Run()
	},
}

var modelPathCmd = &cobra.Command{
	Use:   "path",
	Short: "Print the server list path",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		fmt.Fprintln(cmd.OutOrStdout(), colab.Path())
		return nil
	},
}

var modelImportCmd = &cobra.Command{
	Use:   "import",
	Short: "Import tunnels from an existing colab-cli models.env",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		n, err := colab.ImportLegacy()
		if err != nil {
			return err
		}
		if n == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "nothing to import")
			return nil
		}
		fmt.Fprintf(cmd.OutOrStdout(), "imported %d server(s)\n", n)
		return nil
	},
}

func init() {
	modelListCmd.Flags().Bool("no-probe", false, "Show what is configured without contacting the tunnels")
	modelListCmd.Flags().Bool("json", false, "Output JSON")
	modelAddCmd.Flags().Bool("no-probe", false, "Add the URL without contacting the tunnel")
	modelAddCmd.Flags().String("name", "", "Display label for this server")
	modelRmCmd.Flags().Bool("all", false, "Remove every server")
	modelRmCmd.Flags().Bool("noconnect", false, "Remove every server that is not answering")
	modelRmCmd.Flags().Duration("wait", 10*time.Second, "How long to wait for an answer with --noconnect")

	modelCmd.AddCommand(modelListCmd, modelAddCmd, modelRmCmd, modelEditCmd, modelPathCmd, modelImportCmd)
	rootCmd.AddCommand(modelCmd)
}

// --- implementation --------------------------------------------------------

type modelStatus struct {
	Slot          int      `json:"slot"`
	URL           string   `json:"url"`
	Model         string   `json:"model"`
	Label         string   `json:"label"`
	Reachable     bool     `json:"reachable"`
	LatencyMS     int64    `json:"latency_ms"`
	ContextWindow int      `json:"context_window"`
	MaxOutput     int      `json:"max_output"`
	Vision        bool     `json:"vision"`
	Tools         bool     `json:"tools"`
	EffortLevels  []string `json:"effort_levels"`
	DefaultEffort string   `json:"default_effort"`
	ThinkingOff   bool     `json:"thinking_off"`
	Queryable     bool     `json:"queryable"`
	Disabled      bool     `json:"disabled,omitempty"`
	Error         string   `json:"error,omitempty"`
	Source        []string `json:"source,omitempty"`
}

func modelList(cmd *cobra.Command, noProbe, asJSON bool) error {
	file, err := colab.Load()
	if err != nil {
		return err
	}
	servers := file.Configured()
	if len(servers) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "no Colab servers configured yet.\n\nAdd one with:\n  crush-colab model add <cloudflare-url>\n\nor edit %s\n", file.Path())
		return nil
	}

	prober := colab.ProberFor()
	statuses := make([]modelStatus, 0, len(servers))

	// Disabled servers are listed but not contacted: "disabled" means the
	// user does not want them used, not that they should cost a probe.
	probe := make([]colab.Server, 0, len(servers))
	if !noProbe {
		for _, s := range servers {
			if !s.Disabled {
				probe = append(probe, s)
			}
		}
	}
	bySlot := map[int]modelStatus{}
	if len(probe) > 0 {
		ctx, cancel := context.WithTimeout(cmd.Context(), 45*time.Second)
		defer cancel()
		for _, ep := range prober.ProbeAll(ctx, probe, true) {
			bySlot[ep.Slot] = statusFrom(ep)
		}
	}
	for _, s := range servers {
		st, ok := bySlot[s.Slot]
		if !ok {
			st = modelStatus{Slot: s.Slot, URL: s.URL, Model: s.Model, Label: s.Label()}
			if ep, cached := prober.Cached(s); cached && noProbe {
				st = statusFrom(ep)
				// A cached result is not a promise about right now.
				st.Queryable = false
			}
		}
		st.Disabled = s.Disabled
		statuses = append(statuses, st)
	}

	if asJSON {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(statuses)
	}
	renderStatuses(cmd, file, statuses)
	return nil
}

func statusFrom(ep colab.Endpoint) modelStatus {
	return modelStatus{
		Slot:          ep.Slot,
		URL:           ep.URL,
		Model:         ep.ModelID,
		Label:         ep.Label(),
		Reachable:     ep.Reachable,
		LatencyMS:     ep.LatencyMS,
		ContextWindow: ep.ContextWindow,
		MaxOutput:     ep.MaxOutput,
		Vision:        ep.Vision,
		Tools:         ep.Tools,
		EffortLevels:  ep.EffortLevels,
		DefaultEffort: ep.DefaultEffort,
		ThinkingOff:   ep.ThinkingOff,
		Queryable:     ep.Reachable,
		Error:         ep.Err,
		Source:        ep.Source,
	}
}

func renderStatuses(cmd *cobra.Command, file *colab.File, statuses []modelStatus) {
	color := isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())
	up := lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	down := lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	dim := lipgloss.NewStyle().Faint(true)
	bold := lipgloss.NewStyle().Bold(true)
	if !color {
		up, down, dim, bold = lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle(), lipgloss.NewStyle()
	}

	reachable := 0
	for _, st := range statuses {
		if st.Reachable {
			reachable++
		}
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s\n", bold.Render(fmt.Sprintf("Colab model servers (%d configured, %d answering)", len(statuses), reachable)))
	fmt.Fprintf(cmd.OutOrStdout(), "%s\n\n", dim.Render(file.Path()))

	for _, st := range statuses {
		marker := down.Render("●")
		state := down.Render("offline")
		if st.Disabled {
			state = dim.Render("disabled")
		}
		if st.Reachable && !st.Disabled {
			marker = up.Render("●")
			state = up.Render(fmt.Sprintf("ready · %dms", st.LatencyMS))
		}
		name := st.Label
		if name == "" {
			name = "(model unknown)"
		}
		fmt.Fprintf(cmd.OutOrStdout(), " %s %d  %s\n", marker, st.Slot, bold.Render(name))
		fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", dim.Render(st.URL))
		fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", state)
		if st.Reachable && !st.Disabled {
			facts := []string{fmt.Sprintf("context %s", humanTokens(st.ContextWindow))}
			if st.MaxOutput > 0 {
				facts = append(facts, fmt.Sprintf("max out %s", humanTokens(st.MaxOutput)))
			}
			if st.Vision {
				facts = append(facts, "vision")
			}
			if len(st.EffortLevels) > 0 {
				levels := strings.Join(st.EffortLevels, "/")
				if st.ThinkingOff {
					levels += "/off"
				}
				facts = append(facts, "effort "+levels)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", dim.Render(strings.Join(facts, " · ")))
		} else if st.Error != "" && !st.Disabled {
			fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", down.Render(st.Error))
		}
	}
}

func humanTokens(n int) string {
	switch {
	case n <= 0:
		return "unknown"
	case n%1024 == 0 && n >= 1024:
		return fmt.Sprintf("%dk", n/1024)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func removeUnreachable(cmd *cobra.Command, file *colab.File, wait time.Duration) ([]colab.Server, error) {
	// Disabled servers are not "not answering": they were switched off on
	// purpose, so pruning must leave them alone.
	servers := file.Active()
	if len(servers) == 0 {
		return nil, nil
	}
	prober := colab.ProberFor()
	ctx, cancel := context.WithTimeout(cmd.Context(), wait+30*time.Second)
	defer cancel()

	deadline := time.Now().Add(wait)
	alive := map[string]bool{}
	for attempt := 0; ; attempt++ {
		remaining := make([]colab.Server, 0, len(servers))
		for _, s := range servers {
			if !alive[s.URL] {
				remaining = append(remaining, s)
			}
		}
		// The deadline is only consulted once a probe has run: a wait of
		// zero (or a negative one) means "check right now", not "remove
		// everything without looking".
		if len(remaining) == 0 || (attempt > 0 && !time.Now().Before(deadline)) {
			break
		}
		for _, ep := range prober.ProbeAll(ctx, remaining, true) {
			if ep.Reachable {
				alive[ep.URL] = true
			}
		}
		if attempt > 0 {
			time.Sleep(min(500*time.Millisecond, time.Until(deadline)))
		}
	}

	// Only servers that were probed may be pruned: everything outside
	// Active() was never asked, so it must survive untouched.
	removed := file.RemoveWhere(func(s colab.Server) bool { return s.Active() && !alive[s.URL] })
	if len(removed) == 0 {
		return nil, nil
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].Slot < removed[j].Slot })
	return removed, file.Save()
}

// setServerName records a display label for a slot, adding the key when the
// block has none.
func setServerName(file *colab.File, slot int, name string) error {
	if err := file.SetName(fmt.Sprint(slot), name); err != nil {
		return err
	}
	return file.Save()
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
