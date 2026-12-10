package handlers

import (
	"fmt"
	"log"

	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
	"github.com/eqoa/server/internal/session"
)

func (r *Rehab) pathGifts(pack *invList, rewards []database.ItemCount) ([]database.PathSwapGive, map[int]database.ItemPatternRecord, string) {
	var gifts []database.PathSwapGive
	patterns := make(map[int]database.ItemPatternRecord, len(rewards))
	for _, item := range rewards {
		pat, ok, err := r.inv.ItemPatternByID(item.PatternID)
		if err != nil || !ok || pack == nil {
			return nil, nil, rehabTrouble
		}
		if pack.loreRoom(&pat, item.Count) < item.Count {
			return nil, nil, fmt.Sprintf(loreLine, pat.ItemName)
		}
		patterns[item.PatternID] = pat
		part := database.PathSwapGive{PatternID: pat.PatternID, RemainHP: pat.MaxHP, Charges: r.inv.ItemCharges(pat.PatternID), Count: 1}
		if pat.MaxStack >= 2 {
			part.Count = item.Count
			if i := pack.stackOnto(pat.PatternID, pat.MaxStack); i >= 0 {
				row, ok := pack.at(i)
				if !ok {
					return nil, nil, rehabTrouble
				}
				part.StackID, part.StackWas = row.itemID, row.qty
			}
			gifts = append(gifts, part)
			continue
		}
		for range item.Count {
			gifts = append(gifts, part)
		}
	}
	return gifts, patterns, ""
}

func (r *Rehab) showPathItems(sess *session.Session, serverID uint32, takes []database.PathSwapTake,
	gifts []database.PathSwapGive, ids []int, patterns map[int]database.ItemPatternRecord) {
	pack, bank := sessionInvList(sess), sessionBankList(sess)
	bankChanged := false
	for _, take := range takes {
		l := pack
		if take.Location == database.LocBank {
			l, bankChanged = bank, true
		}
		if l == nil {
			continue
		}
		if i := l.indexOfItem(take.ItemID); i >= 0 && l.took(i, take.N) {
			if take.Location == database.LocBank {
				queueReliable(sess, protocol.OpcodeRemoveBankItem, bankTookPayload(i, take.N))
			} else {
				queueReliable(sess, protocol.OpcodeRemoveInvItem, removeInvItemPayload(i, 0, take.N))
			}
		}
	}
	if bankChanged {
		syncAccountBankOf(serverID)
	}
	for i, gift := range gifts {
		pat := patterns[gift.PatternID]
		row := wireRecord(database.CharInventoryEntry{ItemID: ids[i], Pattern: pat,
			StackLeft: gift.Count, RemainHP: gift.RemainHP, Charges: gift.Charges})
		key, _ := pack.add(row.ItemID, gift.PatternID, gift.Count, pat.MaxStack)
		queueReliable(sess, protocol.OpcodeAddInvItem, addInvItemPayload(&row, key, readsCapes(sess)))
	}
}

func (r *Rehab) showRewardBookSwap(sess *session.Session, serverID uint32, out, in []int, gone, stays []database.CharSpellEntry) (later, ended []string) {
	stayAt := make(map[int]bool, len(stays))
	for _, e := range stays {
		stayAt[e.AddedOrder] = true
	}
	later = takeRows(sess, gone, stayAt)
	came := make(map[int]int, len(in))
	if len(in) > 0 {
		book, err := r.spells.GetCharacterSpells(serverID)
		if err != nil {
			log.Printf("Rehab: character %d's book after the swap: %v (shown at the next login)", serverID, err)
		}
		for _, id := range in {
			for i := range book {
				if book[i].Pattern.SpellID == id {
					SendAbilityAdd(sess, 0, true, &book[i])
					came[id] = book[i].AddedOrder
					break
				}
			}
		}
	}
	ended, _ = r.gw.BookChanged(sess, out, came, r.now())
	return later, ended
}
