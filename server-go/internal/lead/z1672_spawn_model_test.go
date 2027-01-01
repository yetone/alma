package lead

import (
	"testing"
)

// An Alma child runs on the lead chat's own model, or --model's; an unset
// --model no longer falls through to whatever model the person last picked
// in some other chat (#1672).
func TestSpawnModel(t *testing.T) {
	r := newRig(t)
	r.f.threads["lead1"].model = "deepseek:deepseek-chat"
	r.f.threads["lead1"].effort = "high"
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead1"}`)))

	a := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"A","brief":"a"}`)))
	aid := str(at(a, "open.threadId"))
	if m := r.f.threads[aid].model; m != "deepseek:deepseek-chat" || r.f.sentModels[0] != m {
		t.Fatalf("inherited: thread %q, sent %q", m, r.f.sentModels[0])
	}
	if e := r.f.threads[aid].effort; e != "high" || r.f.sentEfforts[0] != e {
		t.Fatalf("inherited effort: thread %q, sent %q", e, r.f.sentEfforts[0])
	}

	b := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead1","title":"B","brief":"b","model":"gemini:gemini-4-carbon"}`)))
	bid := str(at(b, "open.threadId"))
	if m := r.f.threads[bid].model; m != "gemini:gemini-4-carbon" || r.f.sentModels[1] != m {
		t.Fatalf("--model: thread %q, sent %q", m, r.f.sentModels[1])
	}

	// A lead thread with no model of its own leaves the model unset.
	r.f.threads["lead2"] = &fakeThread{title: "No model", projectID: "ws1", state: "idle"}
	must(r.svc.StartLead(r.ctx, obj(t, `{"ref":"alma:lead2"}`)))
	c := must(r.svc.Spawn(r.ctx, obj(t, `{"lead":"alma:lead2","title":"C","brief":"c"}`)))
	cid := str(at(c, "open.threadId"))
	if m := r.f.threads[cid].model; m != "" || r.f.sentModels[2] != "" {
		t.Fatalf("unset lead model: thread %q, sent %q", m, r.f.sentModels[2])
	}
}
