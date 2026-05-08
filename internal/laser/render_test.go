package laser

import (
	"strings"
	"testing"
	"time"
)

func TestRenderMarkdownUsesCompactTree(t *testing.T) {
	var r Report
	r.Tool = "code-laser"
	r.Version = version
	r.GeneratedAt = time.Now()
	r.Input.File = "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java"
	r.Input.Line = 56
	r.Project.Root = "/repo"
	r.Project.Language = "java"
	r.Project.Backend = "jdtls"
	r.Target = Symbol{Name: "addAsParticipant(UUID) : boolean", File: "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java", StartLine: 56}
	r.Limitations = []string{"dynamic calls may be incomplete"}

	parent := r.Target
	check := Symbol{Name: "notNull(T, Object) <T> : T", File: "src/main/java/mc/obliviate/arenacore/util/Check.java", StartLine: 13}
	ready := Symbol{Name: "isReadyToStart() : boolean", File: "src/main/java/mc/obliviate/arenacore/match/IMatch.java", StartLine: 34}
	guest := Symbol{Name: "addAsGuest(UUID) : boolean", File: "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java", StartLine: 78}
	r.Downstream = []Edge{
		{From: parent, To: check, CallSiteFile: parent.File, CallSiteLine: 58},
		{From: parent, To: check, CallSiteFile: parent.File, CallSiteLine: 58},
		{From: parent, To: ready, CallSiteFile: parent.File, CallSiteLine: 72},
		{From: ready, To: guest, CallSiteFile: ready.File, CallSiteLine: 72},
	}

	out := renderMarkdown(r)
	if strings.Count(out, "notNull(T, Object)") != 1 {
		t.Fatalf("expected duplicate edge to render once:\n%s", out)
	}
	if strings.Contains(out, "src/main/java") {
		t.Fatalf("expected markdown symbol paths to use basenames:\n%s", out)
	}
	want := "  - `isReadyToStart() : boolean IMatch.java:34`"
	if !strings.Contains(out, want) {
		t.Fatalf("expected indented child %q in output:\n%s", want, out)
	}
	wantNested := "    - `addAsGuest(UUID) : boolean AbstractMatch.java:78`"
	if !strings.Contains(out, wantNested) {
		t.Fatalf("expected nested child %q in output:\n%s", wantNested, out)
	}
}
