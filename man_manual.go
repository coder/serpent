package serpent

import (
	"io"
	"sort"
	"strings"
)

// ManSources says where WriteManual documents the environment variables and
// YAML keys of options.
type ManSources int

const (
	// ManSourcesInline lists an option's environment variable and YAML key
	// under the option itself.
	ManSourcesInline ManSources = iota
	// ManSourcesSections lists environment variables in an ENVIRONMENT
	// section and YAML keys in a FILES section, as traditional man pages do.
	ManSourcesSections
)

// ManFile is an entry in the FILES section of a manual.
type ManFile struct {
	Path        string
	Description string
}

// WriteManual writes one man page that documents root and every visible
// subcommand, so that "man <root>" covers the whole CLI.
//
// The page has NAME, SYNOPSIS, DESCRIPTION (with the root's options) and
// COMMANDS sections. COMMANDS is an indented tree: each command starts with
// its own name, followed by its USAGE (one line for the name and one for each
// alias), DESCRIPTION and OPTIONS, and then its subcommands, indented one more level. With ManSourcesSections, the
// page also has ENVIRONMENT and FILES sections.
func WriteManual(w io.Writer, root *Command, opts ManOptions) error {
	var m manWriter
	name := root.Name()
	inline := opts.Sources == ManSourcesInline

	date := ""
	if !opts.Date.IsZero() {
		date = opts.Date.Format("2006-01-02")
	}
	m.macro("TH", manQuote(strings.ToUpper(name)), opts.section(), manQuote(date), manQuote(opts.Source), manQuote(opts.Manual))

	// NAME
	m.macro("SH", "NAME")
	summary := opts.Summary
	if summary == "" {
		summary = root.Short
	}
	if summary != "" {
		m.line(manEscape(name) + ` \- ` + manEscape(summary))
	} else {
		m.line(manEscape(name))
	}

	// SYNOPSIS
	m.macro("SH", "SYNOPSIS")
	m.line(manUsage(root, root.Name()))

	// DESCRIPTION, with the root's options.
	m.macro("SH", "DESCRIPTION")
	if root.Deprecated != "" {
		m.macro("PP")
		m.line(`\fBDEPRECATED:\fR ` + manEscape(root.Deprecated))
	}
	for _, s := range []string{root.Short, opts.Description, root.Long} {
		if s != "" {
			m.text(s)
		}
	}
	if len(root.Aliases) > 0 {
		m.macro("PP")
		m.line("Aliases: " + manEscape(strings.Join(root.Aliases, ", ")))
	}
	for i, g := range manOptionGroups(root.Options) {
		switch {
		case g.Name != "":
			m.macro("SS", manQuote(g.Name+" Options"))
		case i == 0:
			m.macro("SS", "Options")
		}
		if g.Description != "" {
			m.text(strings.ReplaceAll(g.Description, "\n", " "))
		}
		for _, opt := range g.Options {
			m.option(opt, inline)
		}
	}

	// COMMANDS
	children := visibleCommands(root.Children)
	if len(children) > 0 {
		m.macro("SH", "COMMANDS")
		for _, child := range children {
			child.Parent = root
			m.command(child, inline)
		}
	}

	if !inline {
		m.environment(root)
	}
	m.files(root, opts.Files, inline)

	_, err := io.WriteString(w, m.String())
	return err
}

// manUsage returns the usage line of cmd, invoked as name, with the command
// in bold.
func manUsage(cmd *Command, name string) string {
	full := name
	if cmd.Parent != nil {
		full = cmd.Parent.FullName() + " " + name
	}
	usage := `\fB` + manEscape(full) + `\fR`
	if _, args, ok := strings.Cut(cmd.Use, " "); ok && strings.TrimSpace(args) != "" {
		usage += " " + manEscape(strings.TrimSpace(args))
	}
	return usage
}

// label writes a bold subheading inside a command's entry.
func (m *manWriter) label(s string) {
	m.macro("PP")
	m.line(`\fB` + s + `\fR`)
	m.tight = true
}

// command writes the entry of cmd and, nested inside it, its subcommands.
func (m *manWriter) command(cmd *Command, inline bool) {
	m.macro("PP")
	m.line(`\fB` + manEscape(cmd.Name()) + `\fR`)
	m.macro("RS", "4")
	m.tight = true

	if cmd.Deprecated != "" {
		m.macro("PP")
		m.line(`\fBDEPRECATED:\fR ` + manEscape(cmd.Deprecated))
	}
	// Each alias gets its own usage line, the way podman-ps(1) lists every
	// name of the command in its synopsis.
	m.label("USAGE")
	m.macro("RS", "4")
	m.tight = false
	for i, n := range append([]string{cmd.Name()}, cmd.Aliases...) {
		if i > 0 {
			m.macro("br")
		}
		m.line(manUsage(cmd, n))
	}
	m.macro("RE")
	if cmd.Short != "" || cmd.Long != "" {
		m.label("DESCRIPTION")
		m.macro("RS", "4")
		for _, s := range []string{cmd.Short, cmd.Long} {
			if s != "" {
				m.text(s)
			}
		}
		m.macro("RE")
	}
	if groups := manOptionGroups(cmd.Options); len(groups) > 0 {
		m.label("OPTIONS")
		m.macro("RS", "4")
		for _, g := range groups {
			if g.Name != "" {
				m.macro("PP")
				m.line(`\fI` + manEscape(g.Name+" Options") + `\fR`)
			}
			if g.Description != "" {
				m.text(strings.ReplaceAll(g.Description, "\n", " "))
			}
			for _, opt := range g.Options {
				m.option(opt, inline)
			}
		}
		m.macro("RE")
	}

	for _, child := range visibleCommands(cmd.Children) {
		child.Parent = cmd
		m.command(child, inline)
	}
	m.macro("RE")
}

type manSourceEntry struct {
	cmd *Command
	opt Option
}

// manSources returns each visible option of root and its visible
// subcommands, in the order the manual documents them.
func manSources(root *Command) []manSourceEntry {
	var out []manSourceEntry
	var walk func(cmd *Command)
	walk = func(cmd *Command) {
		for _, g := range manOptionGroups(cmd.Options) {
			for _, opt := range g.Options {
				out = append(out, manSourceEntry{cmd: cmd, opt: opt})
			}
		}
		for _, child := range visibleCommands(cmd.Children) {
			child.Parent = cmd
			walk(child)
		}
	}
	walk(root)
	return out
}

// sameAs writes which flag of which command an environment variable or YAML
// key sets.
func (m *manWriter) sameAs(e manSourceEntry) {
	where := ""
	if e.cmd.Parent != nil {
		where = ` of \fB` + manEscape(e.cmd.FullName()) + `\fR`
	}
	if e.opt.Flag != "" {
		m.line(`Same as \fB\-\-` + manEscape(e.opt.Flag) + `\fR` + where + `.`)
		return
	}
	m.descriptionLines(e.opt.Description)
	if where != "" {
		m.macro("br")
		m.line("Used by" + strings.TrimPrefix(where, " of") + ".")
	}
}

// environment writes the ENVIRONMENT section: every environment variable of
// the CLI, sorted by name.
func (m *manWriter) environment(root *Command) {
	seen := map[string]bool{}
	var entries []manSourceEntry
	for _, e := range manSources(root) {
		if e.opt.Env == "" || seen[e.opt.Env] {
			continue
		}
		seen[e.opt.Env] = true
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].opt.Env < entries[j].opt.Env })
	m.macro("SH", "ENVIRONMENT")
	for _, e := range entries {
		m.macro("TP")
		m.line(`\fB` + manEscape(e.opt.Env) + `\fR`)
		m.sameAs(e)
	}
}

// files writes the FILES section: the given files and, unless inline is set,
// the YAML keys of each command that reads a configuration file.
func (m *manWriter) files(root *Command, files []ManFile, inline bool) {
	var byCmd [][]manSourceEntry
	if !inline {
		for _, e := range manSources(root) {
			if e.opt.YAML == "" {
				continue
			}
			if n := len(byCmd); n == 0 || byCmd[n-1][0].cmd != e.cmd {
				byCmd = append(byCmd, nil)
			}
			byCmd[len(byCmd)-1] = append(byCmd[len(byCmd)-1], e)
		}
	}
	if len(files) == 0 && len(byCmd) == 0 {
		return
	}
	m.macro("SH", "FILES")
	for _, f := range files {
		m.macro("TP")
		m.line(`\fI` + manEscape(f.Path) + `\fR`)
		m.descriptionLines(f.Description)
	}
	for _, entries := range byCmd {
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].opt.YAMLPath() < entries[j].opt.YAMLPath() })
		m.macro("SS", manQuote(entries[0].cmd.FullName()+" configuration file"))
		m.macro("PP")
		m.line(`\fB` + manEscape(entries[0].cmd.FullName()) + `\fR reads these keys from its YAML configuration file.`)
		for _, e := range entries {
			m.macro("TP")
			m.line(`\fB` + manEscape(e.opt.YAMLPath()) + `\fR`)
			m.sameAs(e)
		}
	}
}
