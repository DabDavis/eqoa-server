package session

import (
	"encoding/json"
	"net"
	"reflect"
	"testing"
	"unsafe"
)

// notKept are the flags and small numbers of a Session that a restart does not carry, and why each may not be.
var notKept = map[string]string{
	"needsNewInstance":    "the client has the instance: the flag would start it over",
	"pendingTermination":  "a session that ends is not kept",
	"ending":              "a session that ends is not kept",
	"ackCallbackFired":    "the login's: its callback is not carried either",
	"worldMismatchLogged": "the log's alone: said once more",
	"stoppedNoted":        "the log's alone: said once more",
	"og":                  "read off the character again (enterFromRecord)",
	"classLabels":         "the player's (entity.KeptPlayer), set by ResumeCharacter",
	"classLabelsOffered":  "goes with classLabels",
	"selectInfo":          "character select's, whose session is a new one",
	"selectInfoOffered":   "character select's",
	"hardcoreClient":      "character select's",
	"hardcoreOffered":     "character select's",
	"ogClient":            "character select's",
	"creationAsked":       "character select's",
	"resumed":             "what Resume itself sets",
	"tutorialOffered":     "read only by a welcome box waiting to go out, which a restart drops (handlers/tutorial.go)",
	"tutorialAnswered":    "the same; the answer itself (tutorial) is kept",
	"serverWorldsResend":  "what restore itself sets from the served worlds kept (ServedWorlds), taken as the character resumes",
}

// Every flag and small number of a session comes through a restart, or is listed in notKept with why not. What a client
// answered to an offer is asked once, at the world entry: one left out leaves everyone who was on line through the
// restart with what an older client gets until they log in again. The merc tags were (2026-11-11), and the Board of
// Memories' window (the GM Jibrish, 2026-12-01: "this was popping up in a window like the who list - but now it uses
// dialogue box").
func TestEveryAnswerComesThroughARestart(t *testing.T) {
	s := NewSession(&net.UDPAddr{IP: net.IPv4(198, 51, 100, 9), Port: 40125}, 0x2EC7D063, 0x2EC7D063, 0x1236, 0xB993, true)
	small := func(f reflect.StructField) bool {
		return f.Type.Kind() == reflect.Bool || f.Type.Kind() == reflect.Uint8
	}
	field := func(s *Session, i int) reflect.Value {
		f := reflect.ValueOf(s).Elem().Field(i)
		return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	}
	fields := reflect.TypeOf(Session{})
	for i := range fields.NumField() {
		if f := fields.Field(i); f.Type.Kind() == reflect.Bool {
			field(s, i).SetBool(true)
		} else if small(f) {
			field(s, i).SetUint(1)
		}
	}
	b, err := json.Marshal(s.Keep())
	if err != nil {
		t.Fatal(err)
	}
	var k Kept
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatal(err)
	}
	r, err := NewManager().Resume(k)
	if err != nil {
		t.Fatal(err)
	}
	listed := 0
	for i := range fields.NumField() {
		f := fields.Field(i)
		if !small(f) {
			continue
		}
		if _, ok := notKept[f.Name]; ok {
			listed++
			continue
		}
		if field(r, i).IsZero() {
			t.Errorf("%s does not come through a restart: carry it in Kept (Keep and restore), or list it in notKept with why not", f.Name)
		}
	}
	if listed != len(notKept) {
		t.Errorf("notKept names %d of Session's flags and small numbers, %d listed", listed, len(notKept))
	}
}
