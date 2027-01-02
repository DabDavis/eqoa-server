package handlers

import (
	"fmt"
	"log"
	"math"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
)

// boxing.go — who plays several characters at once, and a limit on it where a
// GM sets one (a GM, 2026-12-19: "Limited quad, aka not busy areas and raid
// zone rules to be determined based on community feedback"; 2026-12-21: "we
// just need tools for tracking boxing and enforcement"). The GM panel's
// operations are the tools (gmweb/ops_boxing.go); with no rule nothing is
// done to anyone.
//
// One player is the characters of one account and those behind one connection:
// a browser's page is asked of the web relay, so native and browser windows
// count together. An address many may share (the relay's own, unnamed; the
// one-login rule's exempt ones) joins no one, nor does an account a GM
// exempted (a household). Staff are not counted. It cannot tell two people
// behind one address from one person, nor one person behind two: a rule's
// action is the GM's choice for that reason, and watch is the default.
//
// Every boxingEvery each rule is held to the characters inside it. Past its
// limit the last to come are over: told at once, and sent home or logged out
// when the rule's time is up, unless they left by then or the crowd did.

const boxingEvery = 5 * time.Second

// BoxedCharacter is one character in the world, as a rule sees it.
type BoxedCharacter struct {
	ID        entity.EntityID
	Character uint32
	Account   int
	Name      string
	Level     int
	World     int
	X, Z      float64
	Browser   bool
	Device    string // a hash of its client's device, "" where it sent none (boxdevices.go)
	Fighting  string // the creature it attacks
	addr      string // "" where it cannot be told
}

type boxMove struct {
	rule   database.BoxRule
	who    BoxedCharacter
	action string // BoxWarn: tell it; BoxHome, BoxRemove: do it
	held   int
}

type boxKey struct {
	rule int
	char uint32
}

// boxJudge holds the rules to who is where. It keeps when each character came
// into each rule's place and when it was first over.
type boxJudge struct {
	came, over map[boxKey]time.Time
}

func newBoxJudge() *boxJudge {
	return &boxJudge{came: map[boxKey]time.Time{}, over: map[boxKey]time.Time{}}
}

// boxPlayers groups the characters by the player behind them, the one with
// the most first.
func boxPlayers(all []BoxedCharacter, exempt map[int]string) [][]BoxedCharacter {
	return boxGroup(all, func(c BoxedCharacter) []string {
		keys := []string{fmt.Sprint("account ", c.Account)}
		if _, free := exempt[c.Account]; !free && c.addr != "" {
			keys = append(keys, "addr "+c.addr)
		}
		return keys
	})
}

// boxGroup joins the characters that share a key, through each other too, the
// largest group first.
func boxGroup(all []BoxedCharacter, keys func(BoxedCharacter) []string) [][]BoxedCharacter {
	at := map[string]int{}
	parent := make([]int, len(all))
	var root func(int) int
	root = func(i int) int {
		if parent[i] != i {
			parent[i] = root(parent[i])
		}
		return parent[i]
	}
	for i, c := range all {
		parent[i] = i
		for _, k := range keys(c) {
			if j, ok := at[k]; ok {
				parent[root(i)] = root(j)
			} else {
				at[k] = i
			}
		}
	}
	by := map[int][]BoxedCharacter{}
	for i, c := range all {
		by[root(i)] = append(by[root(i)], c)
	}
	out := make([][]BoxedCharacter, 0, len(by))
	for _, g := range by {
		sort.Slice(g, func(a, b int) bool { return g[a].Character < g[b].Character })
		out = append(out, g)
	}
	sort.Slice(out, func(a, b int) bool {
		if len(out[a]) != len(out[b]) {
			return len(out[a]) > len(out[b])
		}
		return out[a][0].Character < out[b][0].Character
	})
	return out
}

func inBoxRule(r database.BoxRule, c BoxedCharacter) bool {
	return r.World < 0 || c.World == r.World && math.Hypot(c.X-r.X, c.Z-r.Z) <= r.Radius
}

// judge is what the rules ask for now.
func (j *boxJudge) judge(now time.Time, players [][]BoxedCharacter, rules []database.BoxRule) []boxMove {
	var out []boxMove
	inside, still := map[boxKey]bool{}, map[boxKey]bool{}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		total := 0
		here := make([][]BoxedCharacter, len(players))
		for i, p := range players {
			for _, c := range p {
				if !inBoxRule(r, c) {
					continue
				}
				k := boxKey{r.ID, c.Character}
				inside[k] = true
				if _, ok := j.came[k]; !ok {
					j.came[k] = now
				}
				here[i] = append(here[i], c)
				total++
			}
		}
		for _, p := range here {
			if len(p) <= r.Most || total-len(p) < r.Crowd {
				continue
			}
			sort.SliceStable(p, func(a, b int) bool {
				return j.came[boxKey{r.ID, p[a].Character}].Before(j.came[boxKey{r.ID, p[b].Character}])
			})
			for _, c := range p[r.Most:] {
				k := boxKey{r.ID, c.Character}
				still[k] = true
				since, known := j.over[k]
				switch {
				case !known:
					j.over[k] = now
					out = append(out, boxMove{r, c, database.BoxWarn, len(p)})
				case (r.Action == database.BoxHome || r.Action == database.BoxRemove) && now.Sub(since) >= time.Duration(r.Grace)*time.Second:
					j.over[k] = now // again after another while, should it not have gone
					out = append(out, boxMove{r, c, r.Action, len(p)})
				}
			}
		}
	}
	for k := range j.came {
		if !inside[k] {
			delete(j.came, k)
		}
	}
	for k := range j.over {
		if !still[k] {
			delete(j.over, k)
		}
	}
	return out
}

// Boxing watches the world and holds the rules.
type Boxing struct {
	db       *database.SQLiteDB
	gw       *entity.World
	playerIP func(*net.UDPAddr) net.IP
	relayed  func(net.IP) bool
	sendHome func(entity.GateTravel)

	mu    sync.Mutex
	judge *boxJudge
	watch boxWatch          // who plays together (boxdevices.go)
	addrs map[string]string // by the game source, once told
	staff map[int]bool      // by account, read again at each pass
	// only, when set, are the accounts whose GM level counts here (auth.staff_accounts)
	only []int
}

// SetStaffAccounts limits who the rules pass over to the staff this server
// names, as its GM powers are limited. None: every account with a GM level.
func (b *Boxing) SetStaffAccounts(ids []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.only = ids
	b.staff = map[int]bool{}
}

// NewBoxing makes one. playerIP is a game source's player's own address, nil
// where it cannot be told; relayed is whether a source is the web relay's.
func NewBoxing(db *database.SQLiteDB, gw *entity.World, playerIP func(*net.UDPAddr) net.IP, relayed func(net.IP) bool, sendHome func(entity.GateTravel)) *Boxing {
	return &Boxing{db: db, gw: gw, playerIP: playerIP, relayed: relayed, sendHome: sendHome,
		judge: newBoxJudge(), addrs: map[string]string{}, staff: map[int]bool{}}
}

// Run watches for as long as the server does, and says each minute how many
// players have one, two, three, four and more characters in the world (the
// "Boxes:" line, read for eqoaclassic.com/online.json).
func (b *Boxing) Run() {
	var said time.Time
	for now := range time.Tick(boxingEvery) {
		b.look(now)
		b.pass(now)
		if now.Sub(said) >= time.Minute {
			said = now
			b.say()
			b.sayDevices()
		}
	}
}

// Sizes is how many players (an account, or one connection: boxPlayers) have
// one, two, three, four, and five or more characters in the world now. Everyone
// is counted, staff too, so it adds up to the count of characters playing.
func (b *Boxing) Sizes() (n [5]int, err error) {
	exempt, err := b.db.BoxExempt()
	if err != nil {
		return n, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range boxPlayers(b.characters(true), exempt) {
		n[min(len(g), len(n))-1]++
	}
	return n, nil
}

func (b *Boxing) say() {
	n, err := b.Sizes()
	if err != nil {
		log.Printf("Boxing: the counts: %v", err)
		return
	}
	log.Printf("Boxes: %d single, %d dual, %d tri, %d quad, %d five or more", n[0], n[1], n[2], n[3], n[4])
}

func (b *Boxing) isStaff(account int) bool {
	if on, ok := b.staff[account]; ok {
		return on
	}
	if len(b.only) > 0 && !slices.Contains(b.only, account) {
		return false
	}
	var level int
	if err := b.db.QueryRow(`SELECT COALESCE(acctlevel, 0) FROM accountinfo WHERE accountid = ?`, account).Scan(&level); err != nil {
		return false // asked again
	}
	b.staff[account] = level > 0
	return level > 0
}

// characters is everyone in the world, the staff only with staffToo. Must be
// called with b.mu held.
func (b *Boxing) characters(staffToo bool) []BoxedCharacter {
	var out []BoxedCharacter
	seen := map[string]bool{}
	for _, p := range b.gw.PlayerStates() {
		if !staffToo && b.isStaff(p.AccountID) {
			continue
		}
		c := BoxedCharacter{ID: p.ID, Character: p.ServerID, Account: p.AccountID, Name: p.Name, Level: p.Level,
			World: int(p.World), X: float64(p.X), Z: float64(p.Z), Fighting: p.Fighting}
		if sess := b.gw.FindSessionByEntityID(p.ID); sess != nil && sess.RemoteAddr() != nil {
			c.Device = sess.Device()
			from := sess.RemoteAddr()
			c.Browser = b.relayed != nil && b.relayed(from.IP)
			src := from.String()
			seen[src] = true
			if _, ok := b.addrs[src]; !ok && b.playerIP != nil {
				if ip := b.playerIP(from); ip != nil {
					b.addrs[src] = ip.String()
				}
			}
			c.addr = b.addrs[src]
		}
		out = append(out, c)
	}
	for src := range b.addrs {
		if !seen[src] {
			delete(b.addrs, src) // the relay's port may be another page's next
		}
	}
	return out
}

func boxedNames(cs []BoxedCharacter) string {
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.Name
	}
	return strings.Join(names, ", ")
}

func (b *Boxing) pass(now time.Time) {
	rules, err := b.db.BoxRules()
	if err != nil {
		log.Printf("Boxing: the rules: %v", err)
		return
	}
	on := false
	for _, r := range rules {
		on = on || r.Enabled
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !on {
		b.judge = newBoxJudge()
		return
	}
	exempt, err := b.db.BoxExempt()
	if err != nil {
		log.Printf("Boxing: the exemptions: %v", err)
		return // no one is held to a rule without them
	}
	clear(b.staff)
	players := boxPlayers(b.characters(false), exempt)
	for _, m := range b.judge.judge(now, players, rules) {
		b.do(now, m, players)
	}
}

func (b *Boxing) do(now time.Time, m boxMove, players [][]BoxedCharacter) {
	var with string
	for _, p := range players {
		for _, c := range p {
			if c.Character == m.who.Character {
				with = boxedNames(p)
			}
		}
	}
	sess := b.gw.FindSessionByEntityID(m.who.ID)
	allows := fmt.Sprintf("%s allows %d of your characters at once", m.rule.Name, m.rule.Most)
	what := ""
	switch m.action {
	case database.BoxWarn:
		what = fmt.Sprintf("%s is over the limit of %d (%d there)", m.who.Name, m.rule.Most, m.held)
		if m.rule.Action != database.BoxWatch && sess != nil {
			line := fmt.Sprintf("%s, and you have %d.", allows, m.held)
			switch m.rule.Action {
			case database.BoxHome:
				line += fmt.Sprintf(" %s will be sent to its bind point in %d seconds.", m.who.Name, m.rule.Grace)
			case database.BoxRemove:
				line += fmt.Sprintf(" %s will be logged out in %d seconds.", m.who.Name, m.rule.Grace)
			}
			SendClientMessage(sess, line)
			what += ", told"
		}
	case database.BoxHome:
		p := b.gw.SessionPlayer(sess)
		if sess == nil || p == nil || p.IsDead() || b.sendHome == nil {
			return // asked again after another while
		}
		SendClientMessage(sess, allows+".")
		b.sendHome(entity.GateTravel{Sess: sess, P: p, Home: m.who.ID, Spell: "Boxing limit"})
		what = m.who.Name + " sent home"
	case database.BoxRemove:
		if sess == nil {
			return
		}
		SendClientMessage(sess, allows+".")
		Eject(sess)
		what = m.who.Name + " logged out"
	}
	log.Printf("Boxing: %s: %s; one player's: %s", m.rule.Name, what, with)
	if err := b.db.LogBoxing(m.rule.Name, with, what, now); err != nil {
		log.Printf("Boxing: not logged: %v", err)
	}
}

// BoxedPlayer is one player with several characters in the world.
type BoxedPlayer struct {
	Characters []BoxedCharacter
	Accounts   int // past one, joined by their connection
}

// Now is every player with least or more characters in the world, the most
// first, and how many characters' connection could not be told.
func (b *Boxing) Now(least int) (players []BoxedPlayer, unknown int, err error) {
	exempt, err := b.db.BoxExempt()
	if err != nil {
		return nil, 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.characters(false)
	for _, c := range all {
		if c.addr == "" {
			unknown++
		}
	}
	for _, g := range boxPlayers(all, exempt) {
		if len(g) < max(least, 1) {
			continue
		}
		accounts := map[int]bool{}
		for _, c := range g {
			accounts[c.Account] = true
		}
		players = append(players, BoxedPlayer{Characters: g, Accounts: len(accounts)})
	}
	return players, unknown, nil
}
