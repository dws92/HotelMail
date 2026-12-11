package store

import "testing"

func TestRuleMatching(t *testing.T) {
	m := &Message{FromName: "Booking.com", FromAddr: "noreply@booking.com", Subject: "Neue Buchung 4711", To: "Rezeption <info@hotel.de>", Cc: "chef@hotel.de"}
	cases := []struct {
		conds []RuleCond
		want  bool
	}{
		{[]RuleCond{{"from", "booking.com"}}, true},
		{[]RuleCond{{"from", "BOOKING"}}, true},
		{[]RuleCond{{"from", "booking.com"}, {"subject", "storniert"}}, false},
		{[]RuleCond{{"subject", "buchung"}, {"to", "chef@"}}, true},
		{[]RuleCond{{"to", "max@"}}, false},
	}
	for i, c := range cases {
		r := &Rule{Enabled: true, Conds: c.conds}
		if got := r.Matches(m); got != c.want {
			t.Errorf("Fall %d: %v", i, got)
		}
	}
	off := &Rule{Enabled: false, Conds: []RuleCond{{"from", "booking"}}}
	if off.Matches(m) {
		t.Error("ausgeschaltete Regel greift")
	}
	first := &Rule{ID: 1, Enabled: true, Conds: []RuleCond{{"subject", "buchung"}}}
	second := &Rule{ID: 2, Enabled: true, Conds: []RuleCond{{"from", "booking"}}}
	if r := FirstMatch([]*Rule{first, second}, m); r == nil || r.ID != 1 {
		t.Error("erste passende Regel muss gewinnen")
	}
}
