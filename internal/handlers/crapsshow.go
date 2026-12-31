package handlers

import (
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// crapsshow.go — a craps table's dice as they are seen (jibrish, 2026-12-31:
// "I need a craps table with animations", "that a gm can safely move").
//
// The roll is settled and kept before anyone is shown it (craps.go): what goes
// out here is only what came of it, so nothing a client does with it moves a
// tunar. Every client near the table that draws the dice (protocol.OpcodeCraps)
// is told the same throw, its seed with it, and draws the same tumble.
//
// The table is an NPC of its own (crapstables.table_npc) near the dealer. All
// that is drawn is drawn in that NPC's frame, so it goes where the table goes,
// and /move of either takes both (crapsMove).

const (
	// crapsShowTime is from a press to its roll told, for a shooter whose client
	// shows the dice: they come to rest just before it.
	crapsShowTime = 2600 * time.Millisecond
	// crapsSeen is how far off a throw is seen.
	crapsSeen = 70
	// crapsSetReach is how far a dealer's table stands from him at most.
	crapsSetReach = 8
	// the bed inside the rails, how high its felt lies and how high the rails
	// stand over it, in the table's own frame: tools/craps_table_look_20261231.py
	// builds it so
	crapsBedWide = 1.44
	crapsBedLong = 2.94
	crapsFelt    = 0.92
	crapsRail    = 0.26
)

// SendCrapsOffer offers the session's client the dice.
func SendCrapsOffer(sess *session.Session) {
	queueReliable(sess, protocol.OpcodeCraps, build(protocol.OpcodeCraps, 3, func(w *buffer.Writer) { w.WriteByte(1) }))
}

// CrapsShowHandler takes a client's answer to the offer.
type CrapsShowHandler struct{}

// NewCrapsShowHandler makes it.
func NewCrapsShowHandler() *CrapsShowHandler { return &CrapsShowHandler{} }

// RegisterHandlers registers the answer.
func (h *CrapsShowHandler) RegisterHandlers(r *Registry) {
	r.Register(protocol.OpcodeCraps, h.HandleCraps)
}

// HandleCraps makes the client's answer its session's, and tells it the tables.
func (h *CrapsShowHandler) HandleCraps(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) < 1 {
		return nil
	}
	sess.SetCraps(min(data[0], 1))
	if c := CrapsGames(); c != nil && data[0] != 0 {
		if body := c.tablesMessage(); body != nil {
			queueReliable(sess, protocol.OpcodeCrapsData, body)
		}
	}
	return nil
}

type crapsBody struct{ b []byte }

func newCrapsBody(kind byte) *crapsBody {
	return &crapsBody{append(binary.LittleEndian.AppendUint16(nil, uint16(protocol.OpcodeCrapsData)), kind)}
}

func (w *crapsBody) u8(v ...byte) { w.b = append(w.b, v...) }
func (w *crapsBody) u32(v int) {
	w.b = binary.LittleEndian.AppendUint32(w.b, uint32(max(0, min(v, math.MaxUint32))))
}
func (w *crapsBody) f32(v ...float32) {
	for _, x := range v {
		w.b = binary.LittleEndian.AppendUint32(w.b, math.Float32bits(x))
	}
}
func (w *crapsBody) str(s string) {
	s = clipRunes(s, 60)
	w.b = append(append(w.b, byte(len(s))), s...)
}

// tablesMessage is the tables told to a client that draws the dice.
func (c *Craps) tablesMessage() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return crapsTablesBody(c.tables)
}

func crapsTablesBody(tables map[string]*database.CrapsTable) []byte {
	names := map[string]bool{}
	for _, t := range tables {
		if t.Table != "" {
			names[t.Table] = true
		}
	}
	all := make([]string, 0, len(names))
	for n := range names {
		all = append(all, n)
	}
	sort.Strings(all)
	all = all[:min(len(all), 32)]
	w := newCrapsBody(1)
	w.u8(byte(len(all)))
	for _, n := range all {
		w.str(n)
		w.f32(crapsBedWide, crapsBedLong, crapsFelt, crapsRail)
	}
	return w.b
}

// tellTables tells every client that draws the dice the tables, when they are
// not as last told.
func (c *Craps) tellTables() {
	if c.gw == nil || c.gw.SessionManager == nil {
		return
	}
	body := c.tablesMessage()
	c.mu.Lock()
	same := string(body) == c.shown
	c.shown = string(body)
	c.mu.Unlock()
	if same {
		return
	}
	c.gw.SessionManager.ForEach(func(s *session.Session) bool {
		if s.CrapsLayout() != 0 && s.CharacterInWorld() {
			queueReliable(s, protocol.OpcodeCrapsData, body)
		}
		return true
	})
}

// suspense is how long after a press its roll is told.
func crapsSuspense(sess *session.Session, t *database.CrapsTable) time.Duration {
	if sess.CrapsLayout() != 0 && t.Table != "" {
		return crapsShowTime
	}
	return diceSuspense
}

// show sends a roll that is kept to every client near that draws the dice.
func (c *Craps) show(p *entity.Player, t *database.CrapsTable, dealer entity.EntityID, r *crapsRoll) {
	world, x, _, z, ok := c.gw.NPCSpot(dealer)
	if !ok || t.Table == "" {
		return
	}
	bet := 0
	for i := range crapsBets {
		if &crapsBets[i] == r.bet {
			bet = i
		}
	}
	after, over := 0, byte(1)
	if r.waits != nil {
		after, over = r.waits.Point, 0
	}
	w := newCrapsBody(2)
	w.str(t.Table)
	w.u8(world)
	w.f32(p.X, p.Y, p.Z)
	w.u32(int(p.CharServerID))
	w.str(p.Name)
	w.u8(byte(r.d1), byte(r.d2))
	w.u32(int(rand.Uint32()))
	w.u8(byte(bet))
	w.u32(r.stake)
	w.u8(byte(r.point), byte(after))
	w.u32(r.pays)
	w.u8(over)
	w.b = binary.LittleEndian.AppendUint16(w.b, uint16(crapsShowTime/time.Millisecond))
	for _, s := range c.gw.SessionsNear(world, x, z, crapsSeen) {
		if s.CrapsLayout() != 0 {
			queueReliable(s, protocol.OpcodeCrapsData, w.b)
		}
	}
}

// --- a GM's move ---

// crapsPiece is one of a dealer and his table, where it stands and is to.
type crapsPiece struct {
	id   int64
	name string
	from database.NPCClone
	to   database.NPCClone
}

// setOf is the dealer and the table npcs row id is of, the row itself first;
// none for any other NPC, or one whose other half is not near it.
func (c *Craps) setOf(id int64) ([]crapsPiece, error) {
	if c == nil {
		return nil, nil
	}
	me, err := c.piece(id)
	if err != nil || me == nil {
		return nil, err
	}
	c.mu.Lock()
	other := ""
	for _, t := range c.tables {
		switch {
		case diceKey(t.NPC) == diceKey(me.name):
			other = t.Table
		case t.Table != "" && diceKey(t.Table) == diceKey(me.name):
			other = t.NPC
		}
	}
	c.mu.Unlock()
	if other == "" {
		return nil, nil
	}
	rows, err := c.db.Query(`SELECT id FROM npcs WHERE npc_name = ? COLLATE NOCASE AND world = ? AND abs(x_coord - ?) <= ? AND abs(z_coord - ?) <= ?`,
		other, me.from.World, me.from.X, crapsSetReach, me.from.Z, crapsSetReach)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, n)
	}
	rows.Close()
	var best *crapsPiece
	far := math.Inf(1)
	for _, n := range ids {
		p, err := c.piece(n)
		if err != nil {
			return nil, err
		}
		if p == nil || n == id {
			continue
		}
		if d := math.Hypot(p.from.X-me.from.X, p.from.Z-me.from.Z); d < far {
			best, far = p, d
		}
	}
	if best == nil || far > crapsSetReach {
		return nil, nil
	}
	return []crapsPiece{*me, *best}, nil
}

func (c *Craps) piece(id int64) (*crapsPiece, error) {
	rec, err := database.NewNPCStore(c.db).GetNPC(int(id))
	if err != nil || rec == nil {
		return nil, err
	}
	p := &crapsPiece{id: id, name: rec.NPCName}
	err = c.db.QueryRow(`SELECT world, x_coord, y_coord, z_coord, facing FROM npcs WHERE id = ?`, id).
		Scan(&p.from.World, &p.from.X, &p.from.Y, &p.from.Z, &p.from.Facing)
	return p, err
}

// crapsPlace turns a set about its first piece, put at at: the other stands to
// it as it did.
func crapsPlace(set []crapsPiece, at database.NPCClone) {
	turn := at.Facing - set[0].from.Facing
	sin, cos := math.Sincos(float64(turn) * 2 * math.Pi / 256)
	for i := range set {
		p := &set[i]
		dx, dz := p.from.X-set[0].from.X, p.from.Z-set[0].from.Z
		p.to = database.NPCClone{World: at.World, X: at.X + dx*cos + dz*sin, Y: at.Y, Z: at.Z + dz*cos - dx*sin,
			Facing: ((p.from.Facing+turn)%256 + 256) % 256}
	}
}

// crapsLevel is how much the floor under a set may rise and fall.
const crapsLevel = 0.35

// crapsStands puts each piece of a set on the floor where it is to stand, and
// says what keeps it from standing there, "" for nothing: ground that is not
// level under the table, the dealer and the shooter, or someone in the way.
func (c *Craps) crapsStands(set []crapsPiece, table string) string {
	var t *crapsPiece
	for i := range set {
		if diceKey(set[i].name) == diceKey(table) {
			t = &set[i]
		}
	}
	if t == nil {
		return ""
	}
	world := uint8(t.to.World)
	sin, cos := math.Sincos(float64(t.to.Facing) * 2 * math.Pi / 256)
	low, high, known := math.Inf(1), math.Inf(-1), 0
	look := func(x, z float64) {
		if f, ok := c.gw.CampfixFloorNear(world, float32(x), float32(t.to.Y), float32(z), 3); ok {
			low, high = min(low, float64(f)), max(high, float64(f))
			known++
		}
	}
	const w, l = crapsBedWide/2 + 0.1, crapsBedLong/2 + 0.1
	for _, o := range [][2]float64{{0, 0}, {-w, -l}, {w, -l}, {-w, l}, {w, l}, {0, l + 0.9}} {
		look(t.to.X+o[1]*sin+o[0]*cos, t.to.Z+o[1]*cos-o[0]*sin)
	}
	for i := range set {
		look(set[i].to.X, set[i].to.Z)
	}
	if known > 0 && high-low > crapsLevel {
		return fmt.Sprintf("the ground is not level there (it rises %.1f under the table, the dealer and the shooter)", high-low)
	}
	for i := range set {
		if f, ok := c.gw.CampfixFloorNear(world, float32(set[i].to.X), float32(set[i].to.Y), float32(set[i].to.Z), 3); ok {
			set[i].to.Y = math.Round(float64(f)*100) / 100
		}
	}
	mine := map[int64]bool{}
	for _, p := range set {
		mine[p.id] = true
	}
	rows, err := c.db.Query(`SELECT id, npc_name, x_coord, z_coord FROM npcs WHERE world = ? AND abs(x_coord - ?) < 6 AND abs(z_coord - ?) < 6 AND abs(y_coord - ?) < 4`,
		t.to.World, t.to.X, t.to.Z, t.to.Y)
	if err != nil {
		return err.Error()
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		var x, z float64
		if err := rows.Scan(&id, &name, &x, &z); err != nil {
			return err.Error()
		}
		if mine[id] || !c.gw.NPCStands(entity.EntityID(id)) {
			continue
		}
		dx, dz := x-t.to.X, z-t.to.Z
		across, along := dx*cos-dz*sin, dx*sin+dz*cos
		inTable := math.Abs(across) < w+0.4 && math.Abs(along) < l+0.4
		for _, p := range set {
			inTable = inTable || math.Hypot(x-p.to.X, z-p.to.Z) < 0.8
		}
		if inTable {
			return name + " stands there"
		}
	}
	return ""
}

// moveCraps is /move with a craps dealer or his table for a target: both go,
// the target where the GM stands, facing as he faces, the other as it stood to
// it. False when the target is neither. A bet that waits on its point is the
// player's and the dealer's name's, not the place's: it is played on there.
func (h *ChatHandler) moveCraps(sess *session.Session, player *entity.Player, id int64, at database.NPCClone, wander bool) bool {
	c := CrapsGames()
	set, err := c.setOf(id)
	if err != nil {
		h.gmReply(sess, "/move: nothing moved: "+err.Error())
		return true
	}
	if set == nil {
		return false
	}
	switch {
	case wander:
		h.gmReply(sess, "/move: a craps table and its dealer do not wander: nothing moved.")
		return true
	case player.Flying:
		h.gmReply(sess, "/move: land first, the craps table goes where you stand: nothing moved.")
		return true
	}
	table := ""
	c.mu.Lock()
	for _, t := range c.tables {
		for _, p := range set {
			if t.Table != "" && diceKey(t.Table) == diceKey(p.name) {
				table = t.Table
			}
		}
	}
	c.mu.Unlock()
	crapsPlace(set, at)
	if why := c.crapsStands(set, table); why != "" {
		h.gmReply(sess, "/move: "+why+": nothing moved.")
		return true
	}
	moves := make([]database.NPCMove, len(set))
	for i, p := range set {
		moves[i] = database.NPCMove{ID: p.id, At: p.to, What: fmt.Sprintf("%s (row %d)", p.name, p.id)}
	}
	if err := h.camps.db.MoveNPCRowsAudited(moves, gmEditOf(sess)); err != nil {
		h.gmReply(sess, "/move: nothing moved: "+err.Error())
		return true
	}
	line := fmt.Sprintf("Moved %s and %s here together.", set[0].name, set[1].name)
	for _, p := range set {
		if _, err := h.upsertRowNPC(p.id); err != nil {
			line += fmt.Sprintf(" %s is not moved in the world yet (at the next start): %v.", p.name, err)
		}
		line += h.mirrorNPC(sess, database.MirrorUpdate, p.id, 0, npcPlaceColumns, "/move in the game: "+p.name) // npcmirror.go
	}
	h.gmReply(sess, line+" Bets on the table stay good. /move undo puts both back.")
	log.Printf("GM: %s moved %s and %s to (%.1f, %.1f, %.1f) world %d facing %d", player.Name, set[0].name, set[1].name, at.X, at.Y, at.Z, at.World, at.Facing)
	return true
}
