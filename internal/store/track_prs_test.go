package store

import "testing"

func TestTrackPRsAddRecordAndWake(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	hookSession(t, s, SessionEvent{Event: SessionStart, ID: "d1", Background: true})
	if _, err := s.db.Exec(`UPDATE sessions SET owner = 'desk', track_id = (SELECT id FROM tracks WHERE name = 'alpha') WHERE id = 'd1'`); err != nil {
		t.Fatal(err)
	}
	const pr = "acme/api#4"
	for range 2 {
		if err := s.AddSessionPR("d1", pr); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddTrackPR("alpha", "bad", ""); err == nil {
		t.Error("bad ref accepted")
	}
	if err := s.AddSessionPR("nobody", "acme/api#5"); err != nil {
		t.Fatal(err)
	}
	list, err := s.WatchedTrackPRs()
	if err != nil || len(list) != 1 || list[0].PR != pr || list[0].Session != "d1" {
		t.Fatalf("watched: %+v %v", list, err)
	}
	id := list[0].TrackID

	if res, err := s.RecordTrackPR(id, pr, TrackPRUpdate{State: PROpen}); err != nil || res.Wake != "" {
		t.Fatalf("first open: %+v %v", res, err)
	}
	if res, err := s.RecordTrackPR(id, pr, TrackPRUpdate{State: PRApproved}); err != nil || res.Wake != "d1" || res.Old != PROpen {
		t.Fatalf("approved: %+v %v", res, err)
	}
	if res, err := s.RecordTrackPR(id, pr, TrackPRUpdate{State: PRApproved}); err != nil || res.Wake != "" {
		t.Fatalf("unchanged: %+v %v", res, err)
	}
	if _, err := s.RecordTrackPR(id, pr, TrackPRUpdate{State: "bogus"}); err == nil {
		t.Error("unknown state accepted")
	}
	if res, err := s.RecordTrackPR(id, pr, TrackPRUpdate{DeployState: "held", DeployDetail: "approval", Notify: true}); err != nil || res.Wake != "d1" {
		t.Fatalf("deploy: %+v %v", res, err)
	}
	if res, err := s.RecordTrackPR(id, pr, TrackPRUpdate{DeployState: "production", Notify: true, Done: true}); err != nil || res.Wake != "d1" {
		t.Fatalf("production: %+v %v", res, err)
	}
	if list, _ := s.WatchedTrackPRs(); len(list) != 0 {
		t.Errorf("a done PR is still watched: %+v", list)
	}
	all, err := s.TrackPRs("alpha")
	if err != nil || len(all) != 1 || all[0].State != PRApproved || all[0].DeployState != "production" || all[0].DoneAt.IsZero() {
		t.Fatalf("listed: %+v %v", all, err)
	}
}
