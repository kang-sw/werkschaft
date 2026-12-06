package wsremoterelay

import "testing"

func TestAccountBodyPreservesUnicodeIdentity(t *testing.T) {
	for _, test := range []struct {
		body  string
		valid bool
	}{
		{`{"label":"snowman \u2603"}`, true},
		{`{"label":"face \ud83d\ude00"}`, true},
		{`{"label":"literal \\ud800"}`, true},
		{`{"label":"replacement \ufffd"}`, true},
		{`{"label":"broken \ud800"}`, false},
		{`{"label":"broken \udfff"}`, false},
		{`{"label":"broken \ud800\u2603"}`, false},
		{"{\"label\":\"invalid " + string([]byte{0xff}) + "\"}", false},
	} {
		t.Run(test.body, func(t *testing.T) {
			var out struct {
				Label string `json:"label"`
			}
			if got := strictJSON([]byte(test.body), &out); got != test.valid {
				t.Fatalf("accepted=%v want %v", got, test.valid)
			}
		})
	}
}
