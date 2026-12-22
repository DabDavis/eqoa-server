package content

import "testing"

func TestNothingLockedIsNil(t *testing.T) {
	if Make(nil, nil) != nil || Make([]Pack{{Name: "a"}}, []Lock{{"a", World, 2}}) != nil {
		t.Fatal("an unlocked pack locks nothing")
	}
	Use(nil)
	if _, on := Locked(World, 2); on {
		t.Fatal("nothing is locked")
	}
	if n, _ := LevelCap(); n != 0 {
		t.Fatal("no level cap")
	}
}

func TestLockedByAnyOfItsPacks(t *testing.T) {
	defer Use(nil)
	locks := []Lock{{"a", Item, 7}, {"b", Item, 7}, {"b", Level, 50}, {"c", Level, 40}, {"a", World, 2}}
	Use(Make([]Pack{{"a", "Pack A", false}, {"b", "", true}, {"c", "C", false}}, locks))
	if title, on := Locked(Item, 7); !on || title != "b" {
		t.Fatalf("item 7: %q %v", title, on)
	}
	if _, on := Locked(World, 2); on {
		t.Fatal("world 2's one pack is unlocked")
	}
	if n, _ := LevelCap(); n != 50 {
		t.Fatalf("level cap %d", n)
	}
	Use(Make([]Pack{{"b", "", true}, {"c", "C", true}}, locks))
	if n, title := LevelCap(); n != 40 || title != "C" {
		t.Fatalf("the lowest cap: %d %q", n, title)
	}
}

func TestBypassIsOneCharacters(t *testing.T) {
	defer func() { Use(nil); SetBypass(5, 1, false) }()
	Use(Make([]Pack{{"a", "A", true}}, []Lock{{"a", Race, 9}}))
	g := Gen()
	SetBypass(5, 1, true)
	if Gen() == g {
		t.Fatal("a bypass moves the generation")
	}
	if _, on := LockedFor(5, Race, 9); on {
		t.Fatal("5 is past the locks")
	}
	if _, on := LockedFor(6, Race, 9); !on || Bypassed(0) {
		t.Fatal("no one else is")
	}
	if !AccountBypassed(1) || AccountBypassed(2) {
		t.Fatal("account 1's alone")
	}
	SetBypass(5, 1, false)
	if _, on := LockedFor(5, Race, 9); !on {
		t.Fatal("put back")
	}
}

func TestNoKindForMasteries(t *testing.T) {
	for _, s := range []string{"cm", "mastery", "", "cms"} {
		if _, err := ParseKind(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
	if k, err := ParseKind(" World "); err != nil || k != World {
		t.Fatal(k, err)
	}
}
