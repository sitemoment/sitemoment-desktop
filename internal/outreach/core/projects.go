// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A project is a contact's Campaign: the choices of `[contacts] campaigns` in the configuration,
// with an optional brief at campaigns/<name>.md. The stored names stay "campaign"; the page calls
// it a project.

// CampaignFolder holds the projects' briefs.
const CampaignFolder = "campaigns"

// MaxProjectName is the longest project name, in characters.
const MaxProjectName = 80

// ProjectName checks a project name and answers it trimmed. The name is also the brief's file
// name, so it can't hold path separators, characters file systems refuse, or start with a dot.
func ProjectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errors.New("Enter a project name.")
	case utf8.RuneCountInString(name) > MaxProjectName:
		return "", fmt.Errorf("A project name can be at most %d characters.", MaxProjectName)
	case !fileNameOK(name):
		return "", errors.New(`A project name can't contain / \ : * ? " < > | or control characters.`)
	case strings.HasPrefix(name, ".") || strings.HasSuffix(name, "."):
		return "", errors.New("A project name can't start or end with a dot.")
	}
	return name, nil
}

func fileNameOK(name string) bool {
	return !strings.ContainsAny(name, `/\:*?"<>|`) && !strings.ContainsFunc(name, unicode.IsControl)
}

// DocumentTitle checks the title of a new document in a project's folder, which is its file name
// without ".md", and answers it trimmed.
func DocumentTitle(title string) (string, error) {
	title = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(title), ".md"))
	switch {
	case title == "":
		return "", errors.New("Enter a document name.")
	case utf8.RuneCountInString(title) > 120:
		return "", errors.New("A document name can be at most 120 characters.")
	case !fileNameOK(title):
		return "", errors.New(`A document name can't contain / \ : * ? " < > | or control characters.`)
	case strings.HasPrefix(title, ".") || strings.HasSuffix(title, "."):
		return "", errors.New("A document name can't start or end with a dot.")
	}
	return title, nil
}

// MaterialsFolder is the folder of a project's working material, beside its brief.
func MaterialsFolder(name string) string { return CampaignFolder + "/" + name }

// BriefPath is the workspace path of a project's brief.
func BriefPath(name string) string { return CampaignFolder + "/" + name + ".md" }

// tomlState is where a scan of TOML text stands between lines: inside a multi-line string, and
// how deep inside arrays and inline tables.
type tomlState struct {
	multiline string // `"""` or `'''` while inside a multi-line string
	depth     int
}

// tomlMark is a significant character of a value: its line, byte offset and the character.
type tomlMark struct {
	line, at int
	char     byte
}

// scan reads one line's fragment from offset from, updating st. It calls mark for every
// character outside strings and comments that isn't white space (strings are reported by their
// closing quote), and stops at a comment.
func (st *tomlState) scan(line string, from int, mark func(at int, c byte)) {
	for i := from; i < len(line); i++ {
		c := line[i]
		if st.multiline != "" {
			if c == '\\' && st.multiline == `"""` {
				i++
				continue
			}
			if strings.HasPrefix(line[i:], st.multiline) {
				// Up to two more quotes may belong to the string (`""""` ends with a quote).
				end := i + 3
				for end < len(line) && line[end] == st.multiline[0] && end-i < 5 {
					end++
				}
				st.multiline = ""
				i = end - 1
				mark(i, line[i])
			}
			continue
		}
		switch {
		case c == '#':
			return
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
		case strings.HasPrefix(line[i:], `"""`) || strings.HasPrefix(line[i:], `'''`):
			st.multiline = line[i : i+3]
			i += 2
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(line) && line[j] != c {
				if c == '"' && line[j] == '\\' {
					j++
				}
				j++
			}
			i = min(j, len(line)-1)
			mark(i, c)
		default:
			switch c {
			case '[', '{':
				st.depth++
			case ']', '}':
				st.depth--
			}
			mark(i, c)
		}
	}
}

// tomlQuote is s as a TOML basic string. Names checked by ProjectName have no control characters.
func tomlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// AddCampaignTo answers the configuration text with name appended to `[contacts] campaigns`.
// Only the lines that must change do: the array gets the item (a multi-line array a new line,
// and a comma after its last item when it had none), or the [contacts] table gets a
// `campaigns` line, or the file gets a [contacts] table at its end. Everything else, comments
// included, keeps its bytes. The result is parsed to check it says what was meant.
func AddCampaignTo(text []byte, name string) ([]byte, error) {
	before, err := ParseConfig(text)
	if err != nil {
		return nil, err
	}
	src := string(text)
	newline := "\n"
	if strings.Contains(src, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.SplitAfter(src, "\n")
	item := tomlQuote(name)

	var st tomlState
	section := ""
	header := -1 // the [contacts] header's line
	key := -1    // the campaigns key's line
	var open, last, close tomlMark
	// collecting is true while the scan is inside the campaigns value; closed once its bracket
	// closed.
	collecting, closed := false, false
	collect := func(i int) func(at int, c byte) {
		first := true
		return func(at int, c byte) {
			switch {
			case !collecting || closed:
			case first && i == key && open.char == 0:
				first = false
				open, last = tomlMark{i, at, c}, tomlMark{i, at, c}
			case st.depth == 0 && c == ']':
				close, closed = tomlMark{i, at, c}, true
			default:
				last = tomlMark{i, at, c}
			}
		}
	}
	for i, line := range lines {
		if st.multiline != "" || st.depth > 0 {
			// A value continued from an earlier line.
			st.scan(line, 0, collect(i))
			if st.multiline == "" && st.depth == 0 {
				collecting = false
			}
			continue
		}
		collecting = false
		trimmed := strings.TrimLeft(line, " \t")
		if t := strings.TrimSpace(trimmed); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			name := strings.Trim(trimmed, " \t\r\n")
			if c := strings.Index(name, "#"); c >= 0 && !strings.Contains(name[:c], `"`) {
				name = strings.TrimSpace(name[:c])
			}
			if strings.HasPrefix(name, "[[") {
				section = "[[" + strings.TrimSpace(strings.Trim(name, "[]")) + "]]"
			} else {
				section = strings.TrimSpace(strings.Trim(name, "[]"))
			}
			if section == "contacts" && header < 0 {
				header = i
			}
			continue
		}
		k, _, isKey := strings.Cut(trimmed, "=")
		if !isKey {
			st.scan(line, 0, func(int, byte) {})
			continue
		}
		valueAt := len(line) - len(trimmed) + len(k) + 1
		if section == "contacts" && strings.TrimSpace(k) == "campaigns" && key < 0 {
			key, collecting = i, true
			st.scan(line, valueAt, collect(i))
			continue
		}
		st.scan(line, valueAt, func(int, byte) {})
	}

	var out string
	switch {
	case key >= 0:
		if open.char != '[' || !closed {
			return nil, fmt.Errorf("[contacts] campaigns in %s isn't a list. Add the project there by hand.", ConfigFile)
		}
		if last.line == close.line {
			// The closing bracket follows the last item (or the opening one) on its line.
			insert := item
			switch last.char {
			case '[':
			case ',':
				insert = " " + item
			default:
				insert = ", " + item
			}
			l := lines[close.line]
			lines[close.line] = l[:close.at] + insert + l[close.at:]
		} else {
			// A multi-line list: the item goes on its own line before the closing bracket.
			indent := func(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " \t"))] }
			line := indent(lines[key]) + "  " + item + "," + newline
			if last.char != '[' {
				line = indent(lines[last.line]) + item
				if last.char == ',' {
					line += ","
				} else {
					l := lines[last.line]
					lines[last.line] = l[:last.at+1] + "," + l[last.at+1:]
				}
				line += newline
			}
			lines = slices.Insert(lines, close.line, line)
		}
		out = strings.Join(lines, "")
	case header >= 0:
		if !strings.HasSuffix(lines[header], "\n") {
			lines[header] += newline
		}
		lines = slices.Insert(lines, header+1, "campaigns = ["+item+"]"+newline)
		out = strings.Join(lines, "")
	default:
		out = src
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += newline
		}
		out += newline + "[contacts]" + newline + "campaigns = [" + item + "]" + newline
	}

	after, err := ParseConfig([]byte(out))
	if err != nil || !slices.Equal(after.Contacts.Campaigns, append(slices.Clone(before.Contacts.Campaigns), name)) {
		return nil, fmt.Errorf("Couldn't add the project to %s automatically. Add it to [contacts] campaigns there by hand.", ConfigFile)
	}
	return []byte(out), nil
}

// AddCampaign appends name to the configuration's campaigns, changing only the lines it must
// (AddCampaignTo). The file is replaced atomically and only if nobody changed it meanwhile.
func (w *Workspace) AddCampaign(name string) error {
	p, err := w.File(ConfigFile)
	if err != nil {
		return err
	}
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	text, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	edited, err := AddCampaignTo(text, name)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(edited); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	if now, err := os.ReadFile(p); err != nil || !bytes.Equal(now, text) {
		return ErrConflict
	}
	return os.Rename(tmp.Name(), p)
}
