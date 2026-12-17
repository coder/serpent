package serpent

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

// ManOptions configures WriteManual.
type ManOptions struct {
	// Section is the manual section. It defaults to "1" (user commands).
	Section string
	// Date is printed in the page footer. The zero value omits the date, which
	// keeps generated pages reproducible.
	Date time.Time
	// Source is printed in the page footer, for example "Coder v2.30.0".
	Source string
	// Manual is printed in the page header, for example "Coder Manual".
	Manual string
	// Summary is the one-line description in the NAME section, which tools
	// like apropos(1) index. It defaults to the root command's Short.
	Summary string
	// Description is extra prose for the DESCRIPTION section of the root
	// command in WriteManual, such as what the product is. It is not shown in
	// --help.
	Description string
	// Sources says where WriteManual documents environment variables and
	// YAML keys.
	Sources ManSources
	// Files lists files for the FILES section of WriteManual.
	Files []ManFile
}

func (o ManOptions) section() string {
	if o.Section == "" {
		return "1"
	}
	return o.Section
}

type manOptionGroup struct {
	Name        string
	Description string
	Options     []Option
}

// manOptionGroups groups the visible options by their full group name. The
// ungrouped options come first, then the groups in lexicographic order.
func manOptionGroups(opts OptionSet) []manOptionGroup {
	sorted := make([]Option, 0, len(opts))
	for _, opt := range opts {
		if !opt.Hidden {
			sorted = append(sorted, opt)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	byName := map[string]int{}
	var groups []manOptionGroup
	for _, opt := range sorted {
		name, desc := "", ""
		if len(opt.Group.Ancestry()) > 0 {
			name, desc = opt.Group.FullName(), opt.Group.Description
		}
		idx, ok := byName[name]
		if !ok {
			idx = len(groups)
			byName[name] = idx
			groups = append(groups, manOptionGroup{Name: name, Description: desc})
		}
		groups[idx].Options = append(groups[idx].Options, opt)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups
}

func visibleCommands(cmds []*Command) []*Command {
	visible := make([]*Command, 0, len(cmds))
	for _, c := range cmds {
		if !c.Hidden {
			visible = append(visible, c)
		}
	}
	sort.SliceStable(visible, func(i, j int) bool { return visible[i].Name() < visible[j].Name() })
	return visible
}

func manTypeHint(opt Option) string {
	switch v := opt.Value.(type) {
	case nil:
		return ""
	case *Bool:
		return ""
	case *Enum:
		return strings.Join(v.Choices, "|")
	case *EnumArray:
		return "[" + strings.Join(v.Choices, "|") + "]"
	default:
		if v.Type() == "bool" {
			return ""
		}
		return v.Type()
	}
}

type manWriter struct {
	strings.Builder
	// tight removes the vertical space before the next paragraph, so the
	// paragraph follows a label or name directly.
	tight bool
}

func (m *manWriter) line(s string) {
	_, _ = m.WriteString(s)
	_ = m.WriteByte('\n')
}

func (m *manWriter) macro(name string, args ...string) {
	parts := append([]string{"." + name}, args...)
	if m.tight && (name == "PP" || name == "TP") {
		m.tight = false
		m.line(".PD 0")
		m.line(strings.Join(parts, " "))
		m.line(".PD")
		return
	}
	m.line(strings.Join(parts, " "))
}

// option writes one option as a tagged paragraph. With inline set, the
// environment variable and YAML key are listed under the option.
func (m *manWriter) option(opt Option, inline bool) {
	var tags []string
	if opt.FlagShorthand != "" {
		tags = append(tags, `\fB\-`+manEscape(opt.FlagShorthand)+`\fR`)
	}
	if opt.Flag != "" {
		tags = append(tags, `\fB\-\-`+manEscape(opt.Flag)+`\fR`)
	}
	if len(tags) == 0 {
		switch {
		case opt.Env != "":
			tags = append(tags, `\fB`+manEscape(opt.Env)+`\fR`)
		case opt.YAML != "":
			tags = append(tags, `\fB`+manEscape(opt.YAMLPath())+`\fR`)
		default:
			tags = append(tags, `\fB`+manEscape(opt.Name)+`\fR`)
		}
	}
	tag := strings.Join(tags, ", ")
	if hint := manTypeHint(opt); hint != "" {
		tag += ` \fI` + manEscape(hint) + `\fR`
	}

	m.macro("TP")
	m.line(tag)
	m.descriptionLines(opt.Description)
	if len(opt.UseInstead) > 0 {
		var names []string
		for _, u := range opt.UseInstead {
			switch {
			case u.Flag != "":
				names = append(names, `\fB\-\-`+manEscape(u.Flag)+`\fR`)
			case u.Env != "":
				names = append(names, `\fB`+manEscape(u.Env)+`\fR`)
			default:
				names = append(names, manEscape(u.Name))
			}
		}
		m.macro("br")
		m.line(`\fBDEPRECATED:\fR use ` + strings.Join(names, ", ") + ` instead.`)
	}
	if inline && opt.Env != "" && opt.Flag != "" {
		m.macro("br")
		m.line(`Environment: \fB` + manEscape(opt.Env) + `\fR`)
	}
	if inline && opt.YAML != "" {
		m.macro("br")
		m.line(`YAML: \fB` + manEscape(opt.YAMLPath()) + `\fR`)
	}
	if opt.Default != "" {
		m.macro("br")
		m.line(`Default: \fI` + manEscape(opt.Default) + `\fR`)
	}
}

// descriptionLines writes s as filled text that stays inside the current
// paragraph, so it works in the body of a .TP.
func (m *manWriter) descriptionLines(s string) {
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			m.macro("br")
			continue
		}
		m.line(manEscapeLine(l))
	}
}

// text writes free-form help text as paragraphs. Paragraphs are separated by
// blank lines. A paragraph whose lines are all indented, such as an example
// command, is kept verbatim with its indentation.
func (m *manWriter) text(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, block := range manBlocks(s) {
		if manIsIndented(block) {
			m.macro("PP")
			m.macro("nf")
			for _, l := range block {
				m.line(manEscapeLine(strings.ReplaceAll(l, "\t", "    ")))
			}
			m.macro("fi")
			continue
		}
		m.macro("PP")
		for _, l := range block {
			m.line(manEscapeLine(strings.TrimSpace(l)))
		}
	}
}

func manBlocks(s string) [][]string {
	var (
		blocks [][]string
		cur    []string
	)
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
				cur = nil
			}
			continue
		}
		// Start a new block where prose and indented lines meet.
		if len(cur) > 0 && manIsIndented([]string{l}) != manIsIndented(cur[len(cur)-1:]) {
			blocks = append(blocks, cur)
			cur = nil
		}
		cur = append(cur, l)
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}
	return blocks
}

func manIsIndented(lines []string) bool {
	for _, l := range lines {
		if !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			return false
		}
	}
	return true
}

// manEscape escapes text for roff. Backslashes become \e, and hyphens become
// \- so that flags and commands render as ASCII hyphen-minus and can be
// copied from the rendered page. Non-ASCII characters become \[uXXXX]
// escapes, because groff reads its input as Latin-1.
func manEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\\':
			_, _ = b.WriteString(`\e`)
		case r == '-':
			_, _ = b.WriteString(`\-`)
		case r == '\uFE0F':
			// Drop the emoji variation selector, which has no glyph.
		case r > unicode.MaxASCII:
			_, _ = fmt.Fprintf(&b, `\[u%04X]`, r)
		default:
			_, _ = b.WriteRune(r)
		}
	}
	return b.String()
}

// manEscapeLine escapes a whole input line. A line that starts with a period
// or an apostrophe would be read as a roff request, so it is prefixed with the
// zero-width \& escape.
func manEscapeLine(s string) string {
	s = manEscape(s)
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "'") {
		s = `\&` + s
	}
	return s
}

func manQuote(s string) string {
	return `"` + strings.ReplaceAll(manEscape(s), `"`, `\(dq`) + `"`
}
