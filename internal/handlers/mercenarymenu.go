package handlers

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/eqoa/pkg/pkg/buffer"
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

// The native menu is a view over the same hires and commands as /merc.
// Values and choices are built on every read and checked again on every set.
type mercMenuField struct {
	id, page, kind byte
	label, value   string
	options        []string
	verb           string
}

func menuValue(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func (m *Mercs) nativeMenuFields(p *entity.Player, row database.MercRow, info *entity.MercInfo) []mercMenuField {
	stance := entity.MercStanceNames[entity.MercStance(row.Stance)]
	fields := []mercMenuField{
		{1, 0, 0, "Stance", strings.Title(stance), []string{"Passive", "Assist", "Aggressive"}, "stance"},
		{2, 0, 0, "Movement", "Follow", []string{"Follow", "Stay", "Camp"}, ""},
	}
	if info != nil {
		if info.Stay {
			fields[1].value = "Stay"
		}
		if info.Camp {
			fields[1].value = "Camp"
		}
	} else {
		fields[0].options, fields[1].options = nil, nil
		fields[1].value = "Unavailable"
	}
	if entity.MercModeName(row.Class, row.Offensive) != "" {
		value := "Defensive"
		if row.Offensive {
			value = "Offensive"
		}
		fields = append(fields, mercMenuField{3, 0, 0, "Mode", value, []string{"Defensive", "Offensive"}, ""})
	} else if mercCocktail(row) {
		value := "Single target"
		if row.AoE {
			value = "Area of effect"
		}
		fields = append(fields, mercMenuField{3, 0, 0, "Mode", value, []string{"Single target", "Area of effect"}, ""})
	}
	if info == nil && len(fields) == 3 {
		fields[2].options = nil
	}
	tags := []string{"None"}
	if p.Level >= entity.MercMasterLevel {
		for _, mc := range m.gw.MercMasterClasses(row.Class, row.Race) {
			tags = append(tags, mc.Name)
		}
	}
	fields = append(fields,
		mercMenuField{4, 1, 0, "Tag", menuValue(row.Master, "None"), tags, "master"},
		mercMenuField{5, 1, 0, "Path", mercPathName(row.Class, mercPathOf(row.Class, row.Path)), nil, ""},
	)
	if kinds := menuPetKinds(row.Class); len(kinds) > 0 {
		pets := []string{"Best"}
		for _, k := range kinds {
			pets = append(pets, k.name)
		}
		fields = append(fields, mercMenuField{6, 1, 0, "Pet", mercPetSaid(row.Class, row.Pet), pets, "pet"})
	}
	if forms := m.wereForms(p.CharServerID); len(forms) > 0 || row.Were != "" {
		values := []string{"None"}
		for _, form := range forms {
			values = append(values, form.name)
		}
		fields = append(fields, mercMenuField{7, 1, 0, "Were form", menuValue(row.Were, "None"), values, "were"})
	}
	helm, look := "Shown", "Shown"
	if row.HideHelm {
		helm = "Hidden"
	}
	if row.HideLook {
		look = "Hidden"
	}
	return append(fields,
		mercMenuField{8, 1, 0, "Helm", helm, []string{"Shown", "Hidden"}, "helm"},
		mercMenuField{9, 1, 0, "Armor", look, []string{"Shown", "Hidden"}, "look"},
		mercMenuField{10, 1, 1, "Name", row.Name, nil, "rename"},
		mercMenuField{11, 1, 1, "Surname", row.Surname, nil, "surname"},
	)
}

// mercStatFields is the menu's third page (2), read only: the merc's health,
// power, armour, stats and resists as it stands, gear and spells counted
// (Heirloom petition 4694); none for a merc not out. A client from before the
// page shows none of it (it draws pages 0 and 1).
func mercStatFields(info *entity.MercInfo) []mercMenuField {
	if info == nil {
		return nil
	}
	out := []mercMenuField{
		{20, 2, 0, "Health", fmt.Sprintf("%d / %d", info.HP, info.MaxHP), nil, ""},
		{21, 2, 0, "Power", fmt.Sprintf("%d / %d", info.Power, info.MaxPower), nil, ""},
		{22, 2, 0, "Armor", fmt.Sprint(info.AC), nil, ""},
	}
	for i, name := range entity.MercStatNames {
		out = append(out, mercMenuField{byte(23 + i), 2, 0, name, fmt.Sprint(info.Stats[i]), nil, ""})
	}
	return out
}

func (h *MercWindowHandler) HandleMenuOffer(sess *session.Session, msg *protocol.Message) error {
	data := msg.Data()
	if len(data) == 1 {
		// 1 the menu, 2 the menu with its stats page: a client of 1 refuses a
		// state with a page it does not know
		sess.SetMercMenu(MercsOn() && (data[0] == 1 || data[0] == 2))
		sess.SetMercMenuStats(data[0] == 2)
	}
	return nil
}

func menuReadString(data []byte, at *int) (string, bool) {
	if *at >= len(data) {
		return "", false
	}
	n := int(data[*at])
	*at += 1
	if n > len(data)-*at {
		return "", false
	}
	value := string(data[*at : *at+n])
	*at += n
	return value, true
}

func (h *MercWindowHandler) HandleMenuAsk(sess *session.Session, msg *protocol.Message) error {
	if !sess.MercMenu() || !MercsOn() || h.world == nil || h.mercs == nil || h.mercs.db == nil {
		return nil
	}
	p := h.world.SessionPlayer(sess)
	data := msg.Data()
	if p == nil || len(data) < 2 || data[0] < 1 || data[0] > database.MercSlots {
		return nil
	}
	slot := int(data[0])
	if data[1] == 0 && len(data) == 2 {
		h.mercs.sendNativeMenu(sess, p, slot)
		return nil
	}
	if data[1] != 1 || len(data) < 12 {
		return nil
	}
	row, exists, err := h.mercs.db.Merc(p.CharServerID, slot)
	token := binary.LittleEndian.Uint64(data[2:10])
	at := 10
	expected, valid := menuReadString(data, &at)
	if !valid || at >= len(data) {
		return nil
	}
	fieldID := data[at]
	at++
	value, valid := menuReadString(data, &at)
	if !valid || at != len(data) {
		return nil
	}
	if err != nil || !exists || uint64(row.Hired.UnixNano()) != token || expected != row.Name {
		SendErrorMessage(sess, "That mercenary has changed. Choose again.")
		h.mercs.sendNativeMenu(sess, p, slot)
		return nil
	}
	var active *entity.MercInfo
	for _, info := range h.world.MercInfosOf(sess) {
		if info.Slot == slot {
			active = &info
			break
		}
	}
	for _, field := range h.mercs.nativeMenuFields(p, row, active) {
		if field.id != fieldID {
			continue
		}
		allowed := field.kind == 1
		for _, option := range field.options {
			allowed = allowed || option == value
		}
		if !allowed || strings.ContainsAny(value, "\r\n\x00") {
			break
		}
		verb := field.verb
		switch fieldID {
		case 2:
			if value == "Camp" && active != nil && active.Camp {
				continue
			}
			verb, value = strings.ToLower(value), ""
		case 3:
			area := value == "Area of effect"
			verb, value = strings.ToLower(value), ""
			if mercCocktail(row) {
				verb = "single"
				if area {
					verb = "aoe"
				}
			}
		case 8, 9:
			value = map[string]string{"Shown": "on", "Hidden": "off"}[value]
		case 11:
			if value == "" {
				value = "clear"
			}
		}
		h.mercs.Command(sess, p, fmt.Sprintf("%d %s %s", slot, verb, value))
		break
	}
	h.mercs.sendNativeMenu(sess, p, slot)
	return nil
}

func (m *Mercs) sendNativeMenu(sess *session.Session, p *entity.Player, slot int) {
	rows, err := m.db.Mercs(p.CharServerID)
	if err != nil {
		SendErrorMessage(sess, mercKitFailed)
		return
	}
	var row *database.MercRow
	for _, r := range rows {
		if r.Slot == slot {
			row = &r
			break
		}
	}
	var info *entity.MercInfo
	for _, active := range m.gw.MercInfosOf(sess) {
		if active.Slot == slot {
			info = &active
			break
		}
	}
	id, status := uint32(0), "Standby"
	var fields []mercMenuField
	var names []string
	size := 6 // opcode and version/slot/count/present
	if row != nil {
		if row.DeadUntil.After(m.now()) {
			status = "Resting"
		}
		if info != nil {
			id, status = info.EntityID, "Active"
		}
		names = []string{row.Name, entity.ClassName(row.Class), entity.RaceName(row.Race), status}
		fields = m.nativeMenuFields(p, *row, info)
		if sess.MercMenuStats() {
			fields = append(fields, mercStatFields(info)...)
		}
		size += 14 // hire identity, entity, level and field count
		for _, name := range names {
			size += 1 + min(len(name), 255)
		}
		for _, f := range fields {
			size += 6 + min(len(f.label), 255) + min(len(f.value), 255)
			for _, option := range f.options {
				size += 1 + min(len(option), 255)
			}
		}
	}
	queueReliable(sess, protocol.OpcodeMercMenuState, build(protocol.OpcodeMercMenuState, size, func(w *buffer.Writer) {
		w.WriteByte(1)
		w.WriteByte(byte(slot))
		w.WriteByte(byte(len(rows)))
		if row == nil {
			w.WriteByte(0)
			return
		}
		w.WriteByte(1)
		token := uint64(row.Hired.UnixNano())
		w.WriteUint32(uint32(token))
		w.WriteUint32(uint32(token >> 32))
		w.WriteUint32(id)
		for _, s := range names {
			writeName8(w, s)
		}
		w.WriteByte(byte(p.Level))
		w.WriteByte(byte(len(fields)))
		for _, f := range fields {
			w.WriteByte(f.id)
			w.WriteByte(f.page)
			w.WriteByte(f.kind)
			writeName8(w, f.label)
			writeName8(w, f.value)
			w.WriteByte(byte(len(f.options)))
			for _, option := range f.options {
				writeName8(w, option)
			}
		}
	}))
}
