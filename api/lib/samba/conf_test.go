package samba

import (
	"reflect"
	"strings"
	"testing"
)

// nasConf is the NAS's real smb.conf (two of its six shares), with a comment
// added to prove comments survive an edit.
const nasConf = `# managed by hand until Cortex
[global]
   min protocol = SMB2
   ea support = yes
   vfs objects = fruit streams_xattr
   map to guest = bad user
   force user = manager
   force group = users
   ; trailing comment in global
[Documents]
   path = /DATA/Documents
   browseable = Yes
   guest ok = No
[Workspace]
   path = /DATA/Workspace
   workgroup = NOT-GLOBAL
`

func TestGlobal(t *testing.T) {
	cases := []struct {
		given string
		text  string
		want  map[string]string
	}{
		{"the NAS config", nasConf, map[string]string{
			"server min protocol": "SMB2", "ea support": "yes", "vfs objects": "fruit streams_xattr",
			"map to guest": "bad user", "force user": "manager", "force group": "users",
		}},
		{"mixed-case keys and extra spaces", "[GLOBAL]\n  WorkGroup   =  HOME  \n  Server  String = nas %h\n", map[string]string{
			"workgroup": "HOME", "server string": "nas %h",
		}},
		{"no global section", "[share]\n path = /x\n", map[string]string{}},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN parsed -> THEN global params", func(t *testing.T) {
			if got := Global(tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShares(t *testing.T) {
	if got := Shares(nasConf); !reflect.DeepEqual(got, []string{"Documents", "Workspace"}) {
		t.Fatalf("GIVEN the NAS config: WHEN shares listed -> THEN Documents, Workspace; got %v", got)
	}
}

func TestSetGlobal(t *testing.T) {
	cases := []struct {
		given, when string
		text        string
		set         map[string]string
		wantGlobal  map[string]string // keys checked in the result's [global]
		absent      []string          // canonical keys that must be gone
		wantLines   []string          // exact lines that must exist
	}{
		{
			given: "the NAS config", when: "min protocol is raised through its alias",
			text: nasConf, set: map[string]string{"server min protocol": "SMB3"},
			wantGlobal: map[string]string{"server min protocol": "SMB3", "force user": "manager"},
			wantLines:  []string{"   min protocol = SMB3"},
		},
		{
			given: "the NAS config", when: "workgroup and server string are added",
			text: nasConf, set: map[string]string{"workgroup": "HOME", "server string": "nas"},
			wantGlobal: map[string]string{"workgroup": "HOME", "server string": "nas"},
			wantLines:  []string{"   workgroup = HOME", "   workgroup = NOT-GLOBAL", "   ; trailing comment in global"},
		},
		{
			given: "the NAS config", when: "guest mapping is cleared",
			text: nasConf, set: map[string]string{"map to guest": ""},
			absent: []string{"map to guest"},
		},
		{
			given: "a duplicated key", when: "it is set",
			text: "[global]\n workgroup = A\n workgroup = B\n", set: map[string]string{"workgroup": "C"},
			wantGlobal: map[string]string{"workgroup": "C"},
		},
		{
			given: "no global section", when: "a key is set",
			text: "[share]\n path = /x\n", set: map[string]string{"workgroup": "HOME"},
			wantGlobal: map[string]string{"workgroup": "HOME"},
			wantLines:  []string{"[share]", " path = /x"},
		},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN only those lines change", func(t *testing.T) {
			out := SetGlobal(tc.text, tc.set)
			g := Global(out)
			for k, v := range tc.wantGlobal {
				if g[k] != v {
					t.Fatalf("%s = %q, want %q\n%s", k, g[k], v, out)
				}
			}
			for _, k := range tc.absent {
				if _, ok := g[k]; ok {
					t.Fatalf("%s still set\n%s", k, out)
				}
			}
			lines := strings.Split(out, "\n")
			for _, want := range tc.wantLines {
				found := false
				for _, l := range lines {
					found = found || l == want
				}
				if !found {
					t.Fatalf("missing line %q\n%s", want, out)
				}
			}
			if !reflect.DeepEqual(Shares(out), Shares(tc.text)) {
				t.Fatalf("shares changed: %v -> %v", Shares(tc.text), Shares(out))
			}
		})
	}
}

func TestSetGlobalNoChangeKeepsBytes(t *testing.T) {
	if out := SetGlobal(nasConf, map[string]string{"server min protocol": "SMB2"}); out != nasConf {
		t.Fatalf("GIVEN the NAS config: WHEN set to its current value -> THEN identical bytes; got\n%s", out)
	}
}

func TestParseShow(t *testing.T) {
	out := "Id=smbd.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nActiveEnterTimestamp=Sat 2026-11-14 21:10:00 MST\n\n" +
		"Id=nmbd.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nUnitFileState=\n"
	want := []Unit{
		{Name: "smbd", Load: "loaded", Active: "active", Sub: "running", UnitFile: "enabled", Since: "Sat 2026-11-14 21:10:00 MST"},
		{Name: "nmbd", Load: "not-found", Active: "inactive", Sub: "dead"},
	}
	if got := ParseShow(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("GIVEN two show blocks: WHEN parsed -> THEN two units; got %+v", got)
	}
}

func TestTestparmProblems(t *testing.T) {
	cases := []struct {
		given string
		out   string
		want  int
	}{
		{"a clean load", "Load smb config files from /x\nLoaded services file OK.\nWeak crypto is allowed by GnuTLS\n\nServer role: ROLE_STANDALONE\n", 0},
		{"an unknown parameter", "Load smb config files from /x\nUnknown parameter encountered: \"bogus\"\nIgnoring unknown parameter \"bogus\"\nLoaded services file OK.\n", 2},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN scanned -> THEN problem count", func(t *testing.T) {
			if got := TestparmProblems(tc.out); len(got) != tc.want {
				t.Fatalf("got %v, want %d", got, tc.want)
			}
		})
	}
}

func TestSections(t *testing.T) {
	got := Sections(nasConf)
	want := []Section{
		{Name: "Documents", Params: []Param{{"path", "/DATA/Documents"}, {"browseable", "Yes"}, {"guest ok", "No"}}},
		{Name: "Workspace", Params: []Param{{"path", "/DATA/Workspace"}, {"workgroup", "NOT-GLOBAL"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GIVEN the NAS config: WHEN sections parsed -> THEN shares with params in order; got %+v", got)
	}
}

func TestShareSectionEdits(t *testing.T) {
	cases := []struct {
		given, when string
		edit        func(string) string
		wantNames   []string
		check       func(t *testing.T, out string)
	}{
		{
			given: "the NAS config", when: "Documents is repointed and an alias key is replaced",
			edit: func(s string) string {
				return SetParams(s, "documents", map[string]string{"path": "/mnt/PROBOX/Documents", "browseable": "", "read only": "no"})
			},
			wantNames: []string{"Documents", "Workspace"},
			check: func(t *testing.T, out string) {
				p := Sections(out)[0].Params
				want := []Param{{"path", "/mnt/PROBOX/Documents"}, {"guest ok", "No"}, {"read only", "no"}}
				if !reflect.DeepEqual(p, want) {
					t.Fatalf("params %+v\n%s", p, out)
				}
				if Global(out)["force user"] != "manager" || Sections(out)[1].Params[0].Value != "/DATA/Workspace" {
					t.Fatalf("other sections changed\n%s", out)
				}
			},
		},
		{
			given: "the NAS config", when: "a new share is added",
			edit: func(s string) string {
				return SetParams(s, "Backup", map[string]string{"path": "/mnt/BACKUP", "read only": "yes", "comment": ""})
			},
			wantNames: []string{"Documents", "Workspace", "Backup"},
			check: func(t *testing.T, out string) {
				if !strings.HasSuffix(out, "[Backup]\n   path = /mnt/BACKUP\n   read only = yes\n") {
					t.Fatalf("new section not appended cleanly:\n%q", out)
				}
			},
		},
		{
			given: "the NAS config", when: "Workspace is renamed",
			edit:      func(s string) string { return RenameSection(s, "WORKSPACE", "Projects") },
			wantNames: []string{"Documents", "Projects"},
			check: func(t *testing.T, out string) {
				if Sections(out)[1].Params[0].Value != "/DATA/Workspace" {
					t.Fatalf("body lost\n%s", out)
				}
			},
		},
		{
			given: "the NAS config", when: "Documents is removed",
			edit:      func(s string) string { return RemoveSection(s, "Documents") },
			wantNames: []string{"Workspace"},
			check: func(t *testing.T, out string) {
				if strings.Contains(out, "/DATA/Documents") || !strings.Contains(out, "; trailing comment in global") {
					t.Fatalf("wrong lines removed\n%s", out)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN only that section changes", func(t *testing.T) {
			out := tc.edit(nasConf)
			if got := Shares(out); !reflect.DeepEqual(got, tc.wantNames) {
				t.Fatalf("shares %v, want %v\n%s", got, tc.wantNames, out)
			}
			tc.check(t, out)
		})
	}
}
