package entity

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// keyNames are effect names as they come: the key's own separators, letters past
// ASCII and none.
var keyNames = []string{"", "Spirit of Wolf", "Elemental|Ward", "Frost\x00Bite", "Dûnn's Aid", strings.Repeat("a long name ", 40)}

// groupEffectsKeyText is groupEffectsKey as it was written until 2026-12-27.
func groupEffectsKeyText(set []memberEffects, v2 bool, now time.Time) string {
	if !v2 {
		return string(encodeGroupEffects(set, false))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d\x00", len(set))
	for _, m := range set {
		fmt.Fprintf(&b, "%d\x01", m.id)
		for i, e := range m.effects {
			if i == GroupEffectsMost {
				break
			}
			end := int64(-1)
			if e.leftMS != buffNoEnd {
				end = (now.UnixMilli() + int64(e.leftMS) + 500) / 1000
			}
			fmt.Fprintf(&b, "%d|%d|%s\x00", e.icon, end, e.name)
		}
	}
	return b.String()
}

// buffWindowKeyText is buffWindowKey as it was written until 2026-12-27.
func buffWindowKeyText(lines []BuffWindowLine, now time.Time) string {
	var b strings.Builder
	for _, l := range lines {
		end := int64(-1)
		if l.LeftMS != buffNoEnd {
			end = (now.UnixMilli() + int64(l.LeftMS) + 500) / 1000
		}
		fmt.Fprintf(&b, "%d|%v|%d|%d|%d|%d|%s\x00", l.Whose, l.Removable, l.ID, l.Icon, end, l.Stacks, l.Name)
	}
	return b.String()
}

// The buff windows' keys are the text they always were, whatever the effects, also past the
// room they are written in; and looking at a set that did not change makes no garbage.
func TestTheBuffKeysAreTheSameText(t *testing.T) {
	r := rand.New(rand.NewSource(27))
	left := func() uint32 {
		return []uint32{0, 499, 500, 1500, r.Uint32() >> 8, buffNoEnd}[r.Intn(6)]
	}
	start := time.Date(2026, 12, 27, 5, 40, 0, 0, time.UTC)
	for n := range 4000 {
		now := start.Add(time.Duration(r.Int63n(int64(time.Hour))))
		var set []memberEffects
		for range r.Intn(5) {
			m := memberEffects{id: r.Uint32()}
			for range r.Intn(GroupEffectsMost + 3) {
				m.effects = append(m.effects, memberEffect{icon: r.Uint32() >> uint(r.Intn(32)), leftMS: left(), name: keyNames[r.Intn(len(keyNames))]})
			}
			set = append(set, m)
		}
		var room [keyRoom]byte
		for _, v2 := range []bool{false, true} {
			if got, want := string(groupEffectsKey(room[:0], set, v2, now)), groupEffectsKeyText(set, v2, now); got != want {
				t.Fatalf("set %d, v2 %v:\n got %q\nwant %q", n, v2, got, want)
			}
		}
		var lines []BuffWindowLine
		for range r.Intn(30) {
			lines = append(lines, BuffWindowLine{Whose: uint8(r.Intn(256)), Removable: r.Intn(2) == 0, ID: r.Uint32(), Icon: r.Uint32(),
				LeftMS: left(), Name: keyNames[r.Intn(len(keyNames))], Stacks: uint8(r.Intn(BuffWindowStacksMost + 1))})
		}
		if got, want := string(buffWindowKey(room[:0], lines, now)), buffWindowKeyText(lines, now); got != want {
			t.Fatalf("lines %d:\n got %q\nwant %q", n, got, want)
		}
	}
	set := []memberEffects{{id: 7, effects: []memberEffect{{icon: 1, leftMS: 5000, name: "Spirit of Wolf"}, {icon: 2, leftMS: buffNoEnd, name: "Aid"}}}}
	lines := []BuffWindowLine{{ID: 7, Icon: 9, LeftMS: 5000, Name: "Spirit of Wolf"}}
	sentSet, sentLines := groupEffectsKeyText(set, true, start), buffWindowKeyText(lines, start)
	if made := testing.AllocsPerRun(100, func() {
		var room [keyRoom]byte
		if string(groupEffectsKey(room[:0], set, true, start)) != sentSet || string(buffWindowKey(room[:0], lines, start)) != sentLines {
			t.Fatal("the same set has another key")
		}
	}); made != 0 {
		t.Fatalf("a look at unchanged effects makes %v allocations", made)
	}
}

// A game race's rows made once are the ones made at every asking before, for every race and
// each of a server's settings, also after everything that reads them has; and asking makes
// no garbage.
func TestTheGameRacesRowsMadeOnce(t *testing.T) {
	was := Creation()
	t.Cleanup(func() { SetCreationRules(was) })
	for range 2 { // the second time after the readers below
		for _, skins := range []bool{false, true} {
			for _, tattoos := range []bool{false, true} {
				rules := was
				rules.Skins, rules.Tattoos = skins, tattoos
				SetCreationRules(rules)
				for race := -1; race <= 12; race++ {
					want := makeGameRaceRows(race, skins, tattoos)
					got := gameRaceRows(race)
					if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
						t.Fatalf("race %d, skins %v, tattoos %v:\n got %+v\nwant %+v", race, skins, tattoos, got, want)
					}
					if len(got) != cap(got) {
						t.Fatalf("race %d: %d rows in room for %d: one more would be written in the shared ones", race, len(got), cap(got))
					}
					if made := testing.AllocsPerRun(20, func() { gameRaceRows(race) }); made != 0 {
						t.Fatalf("race %d: asking makes %v allocations", race, made)
					}
					for answer := range uint32(raceAnswerNewest) + 1 {
						RaceOptionsFor(race, answer)
					}
				}
			}
		}
	}
}
