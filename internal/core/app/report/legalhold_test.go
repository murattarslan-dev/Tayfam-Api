package report

import (
	"testing"

	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

// TestAutoLegalHold (issue #378; ADR-0012 "Delil dondurma", ADR-0049): a
// child safety or violence report holds its target in the same
// transaction (the reported content, or the report itself for a direct
// message); other reasons do not; a second report about the same target
// does not open a second hold.
func TestAutoLegalHold(t *testing.T) {
	e := setup(t)
	chat := e.withChat(t)
	c := e.crew(t)
	q := e.ask(t, c, c.member)

	child := e.report(t, c, c.member2, TargetQuestion, q, ReasonChildSafety)
	e.report(t, c, c.mod, TargetQuestion, q, ReasonViolence)
	spam := e.report(t, c, c.member2, TargetQuestion, e.ask(t, c, c.member), ReasonSpam)
	in := dmInput(chat.message(c.member))
	in.Reason = ReasonViolence
	dm, _, err := e.svc.Create(ctx, c.member2, id.ID{}, in)
	must(t, err)

	type hold struct {
		targetType, category, source string
		target, tayfa, report        id.ID
	}
	rows, err := e.pool.Query(ctx, `SELECT target_type, category, source, target_id, coalesce(tayfa_id, '00000000-0000-0000-0000-000000000000'), report_id
		FROM legal_holds WHERE released_at IS NULL ORDER BY created_at, id`)
	must(t, err)
	var got []hold
	for rows.Next() {
		var h hold
		var target, tayfa, report [16]byte
		must(t, rows.Scan(&h.targetType, &h.category, &h.source, &target, &tayfa, &report))
		h.target, h.tayfa, h.report = id.ID(target), id.ID(tayfa), id.ID(report)
		got = append(got, h)
	}
	must(t, rows.Err())
	want := []hold{
		{"question", "child_safety", "report", q, c.tayfa, child.ID},
		{"report", "violence", "report", dm.ID, id.ID{}, dm.ID},
	}
	if len(got) != len(want) {
		t.Fatalf("bekletmeler = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d. bekletme = %+v, beklenen %+v", i, got[i], want[i])
		}
	}
	for _, h := range got {
		if h.report == spam.ID {
			t.Error("spam şikâyeti bekletme açtı")
		}
	}
}
