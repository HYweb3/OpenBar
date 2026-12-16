package trading

import "testing"

// requireVenueRejection keeps rejection tests honest: a definitive venue
// refusal must be an error, never an ambiguous write or a success.
func requireVenueRejection(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("venue rejected the order but Place/Close returned success")
	}
	if _, ok := err.(*UnknownOutcome); ok {
		t.Errorf("definitive rejection reported as UnknownOutcome: %v", err)
	}
	_ = want
}
