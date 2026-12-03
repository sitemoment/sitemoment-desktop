// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const stagesTOML = "stages = [\n  { label = \"A\", role = \"open\" },\n  { label = \"[B]\", role = \"waiting\" },\n  { label = \"C\", role = \"active\" },\n]\n"

func TestAddCampaignTo(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"empty list", "version = 1\n" + stagesTOML + "\n[contacts]\n# Projects, one per outreach.\ncampaigns = []  # keep\nsummary_prompt = \"x\"\n",
			"version = 1\n" + stagesTOML + "\n[contacts]\n# Projects, one per outreach.\ncampaigns = [\"New\"]  # keep\nsummary_prompt = \"x\"\n"},
		{"one-line list", stagesTOML + "[contacts]\ncampaigns = [\"Paper\", 'Users']\n",
			stagesTOML + "[contacts]\ncampaigns = [\"Paper\", 'Users', \"New\"]\n"},
		{"trailing comma", stagesTOML + "[contacts]\ncampaigns = [\"Paper\",]\n",
			stagesTOML + "[contacts]\ncampaigns = [\"Paper\", \"New\"]\n"},
		{"multi-line with trailing comma", stagesTOML + "[contacts]\ncampaigns = [\n    \"Paper\", # the KHP paper\n    \"Users\",\n]\n",
			stagesTOML + "[contacts]\ncampaigns = [\n    \"Paper\", # the KHP paper\n    \"Users\",\n    \"New\",\n]\n"},
		{"multi-line without trailing comma", stagesTOML + "[contacts]\ncampaigns = [\n  \"Paper\" # no comma\n]\n",
			stagesTOML + "[contacts]\ncampaigns = [\n  \"Paper\", # no comma\n  \"New\"\n]\n"},
		{"empty multi-line", stagesTOML + "[contacts]\n  campaigns = [\n  ]\n",
			stagesTOML + "[contacts]\n  campaigns = [\n    \"New\",\n  ]\n"},
		{"no campaigns key", stagesTOML + "[contacts] # settings\nsummary_prompt = \"\"\"\n[contacts]\ncampaigns = []\n\"\"\"\n[[fields]]\ntitle = \"Plan\"\n",
			stagesTOML + "[contacts] # settings\ncampaigns = [\"New\"]\nsummary_prompt = \"\"\"\n[contacts]\ncampaigns = []\n\"\"\"\n[[fields]]\ntitle = \"Plan\"\n"},
		{"no contacts table", stagesTOML + "[outreach]\ndaily_limit = 5",
			stagesTOML + "[outreach]\ndaily_limit = 5\n\n[contacts]\ncampaigns = [\"New\"]\n"},
		{"campaigns of another table is left alone", stagesTOML + "[other]\ncampaigns = [\"x\"]\n[contacts]\ncampaigns = []\n",
			stagesTOML + "[other]\ncampaigns = [\"x\"]\n[contacts]\ncampaigns = [\"New\"]\n"},
		{"CRLF", strings.ReplaceAll(stagesTOML+"[contacts]\ncampaigns = [\n  \"Paper\",\n]\n", "\n", "\r\n"),
			strings.ReplaceAll(stagesTOML+"[contacts]\ncampaigns = [\n  \"Paper\",\n  \"New\",\n]\n", "\n", "\r\n")},
	} {
		got, err := AddCampaignTo([]byte(c.in), "New")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if string(got) != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	// Quotes and backslashes are escaped.
	got, err := AddCampaignTo([]byte(stagesTOML+"[contacts]\ncampaigns = []\n"), `KHP "paper" \ v2`)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := ParseConfig(got); !slices.Equal(c.Contacts.Campaigns, []string{`KHP "paper" \ v2`}) {
		t.Errorf("escaped: %s", got)
	}
	// What it can't edit safely, it refuses.
	for _, in := range []string{stagesTOML + "[contacts]\ncampaigns = \"x\"\n", stagesTOML + "contacts = { campaigns = [] }\n"} {
		if _, err := AddCampaignTo([]byte(in), "New"); err == nil {
			t.Errorf("edited %q", in)
		}
	}
}

func TestProjectName(t *testing.T) {
	for _, ok := range []string{"KHP paper", "  Product users ", "v2.0 launch", "论文合作", "A-B_C (2027)"} {
		if name, err := ProjectName(ok); err != nil || name != strings.TrimSpace(ok) {
			t.Errorf("%q: %q, %v", ok, name, err)
		}
	}
	for _, bad := range []string{"", "   ", "a/b", `a\b`, "a:b", "what?", `say "hi"`, ".hidden", "end.", "..", "tab\there", strings.Repeat("x", MaxProjectName+1)} {
		if _, err := ProjectName(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestWorkspaceAddCampaign(t *testing.T) {
	ws, err := CreateWorkspace(filepath.Join(t.TempDir(), "ws"), "expert-outreach")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ws.Root, ConfigFile)
	before, _ := os.ReadFile(p)
	if err := ws.AddCampaign("KHP paper"); err != nil {
		t.Fatal(err)
	}
	if err := ws.AddCampaign("Product users"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	want := strings.Replace(string(before), "campaigns = []", `campaigns = ["KHP paper", "Product users"]`, 1)
	if string(after) != want {
		t.Errorf("only the campaigns line may change:\n%s", after)
	}
	c, err := ws.LoadConfig()
	if err != nil || !slices.Equal(c.Contacts.Campaigns, []string{"KHP paper", "Product users"}) {
		t.Errorf("config %+v, %v", c, err)
	}
	// A configuration that no longer parses is not touched.
	os.WriteFile(p, []byte("stages = ["), 0o644)
	if err := ws.AddCampaign("X"); err == nil {
		t.Error("a broken configuration was edited")
	}
	if b, _ := os.ReadFile(p); string(b) != "stages = [" {
		t.Errorf("changed: %q", b)
	}
}

func TestPlaybookCampaign(t *testing.T) {
	pb, ok := ParsePlaybook("playbooks/khp.md", "---\nkind: context\nlabel: KHP paper\ncampaign: \"KHP: paper\"\n---\nThe paper.\n")
	if !ok || pb.Campaign != "KHP: paper" || pb.Kind != "context" {
		t.Errorf("context %+v", pb)
	}
	pb, ok = ParsePlaybook("playbooks/general.md", "---\nkind: context\n---\nFor everyone.\n")
	if !ok || pb.Campaign != "" {
		t.Errorf("unscoped context %+v", pb)
	}
	// Only a business context is limited to a project.
	pb, ok = ParsePlaybook("playbooks/p.md", "---\nkind: purpose\ncampaign: X\n---\nDo it.\n")
	if !ok || pb.Campaign != "" {
		t.Errorf("purpose %+v", pb)
	}
}

func TestWorkspaceGitignore(t *testing.T) {
	ws, err := CreateWorkspace(filepath.Join(t.TempDir(), "ws"), "blank")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ws.Root, GitignoreFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal("no .gitignore in a new workspace")
	}
	ignored := strings.Fields(strings.Join(slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return strings.HasPrefix(l, "#") }), "\n"))
	if !slices.Equal(ignored, []string{".outreachdex.lock", ".globalcontact.lock", ".write-*", ".khp-staging-*", ".DS_Store"}) {
		t.Errorf("ignored %v", ignored)
	}
	// Content is never ignored.
	for _, l := range ignored {
		for _, content := range []string{ContactsFile, "mail", "drafts", "people", "campaigns", ConfigFile} {
			if ok, _ := filepath.Match(l, content); ok {
				t.Errorf("%s ignores %s", l, content)
			}
		}
	}

	// Opening a workspace without one writes it; one that exists is left as it is.
	os.Remove(p)
	if _, err := OpenWorkspace(ws.Root); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(p); string(again) != string(b) {
		t.Errorf("on open: %q", again)
	}
	os.WriteFile(p, []byte("mine\n"), 0o600)
	if _, err := OpenWorkspace(ws.Root); err != nil {
		t.Fatal(err)
	}
	if mine, _ := os.ReadFile(p); string(mine) != "mine\n" {
		t.Errorf("an existing .gitignore changed: %q", mine)
	}
	// A folder that can't be written to still opens.
	os.Remove(p)
	os.Chmod(ws.Root, 0o555)
	defer os.Chmod(ws.Root, 0o755)
	if _, err := OpenWorkspace(ws.Root); err != nil {
		t.Errorf("read-only workspace: %v", err)
	}
}

func TestDocumentTitle(t *testing.T) {
	for in, want := range map[string]string{" Paper draft ": "Paper draft", "Checklist.md": "Checklist", "v1.2 notes": "v1.2 notes"} {
		if got, err := DocumentTitle(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", ".md", "a/b", "../x", ".hidden", "x:y"} {
		if _, err := DocumentTitle(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
