package entity

// The stock blockers stop the client at the seals. The encounter also keeps
// the passages shut on the server, including while movement checks only log.
func (w *World) playerIcetombRaidLocked(p *Player) *icetombFight {
	if p.World != 20 || p.Instance == 0 {
		return nil
	}
	if in := w.dungeons.insts[p.Instance]; in != nil && in.icetomb != nil && in.icetomb.raid != nil {
		return in.icetomb
	}
	return nil
}

func (w *World) icetombSealBetweenLocked(f *icetombFight, before [3]float32, x, y, z float32) EntityID {
	for i, id := range [...]EntityID{f.blockers[icetombWest], f.blockers[icetombEast]} {
		if n := w.NPCs[id]; n != nil && icetombCrossesSeal(n, i, before, x, y, z) {
			return id
		}
	}
	if f.raid == nil {
		return 0
	}
	for _, id := range f.raid.ramp {
		if n := w.NPCs[id]; n != nil && icetombCrossesSeal(n, int(icetombRooms), before, x, y, z) {
			return id
		}
	}
	return 0
}

func icetombCrossesSeal(n *NPC, seal int, from [3]float32, x, y, z float32) bool {
	half := n.Size * blockerHalf
	if segmentEntersBox(n, half, from[0], from[1]+mcMiddle, from[2], x, y+mcMiddle, z) {
		return true
	}
	// A player can start inside the blocker after a reconnect. Close the
	// inward crossing at its center even then, and account for jumps without
	// stopping movement on the separate floor beneath the ramp.
	a, b, u, v := from[0]-n.X, x-n.X, from[2]-n.Z, z-n.Z
	if seal == int(icetombWest) {
		a, b = -a, -b
	}
	if seal == int(icetombRooms) {
		a, b, u, v = u, v, a, b
	}
	if a > 0 || b <= 0 {
		return false
	}
	t := -a / (b - a)
	height, along := from[1]+t*(y-from[1]), u+t*(v-u)
	return absf(along) <= half+.5 && height >= n.Y-half-1 && height <= n.Y+half+4
}

func (w *World) clearIcetombSealTurnBackLocked(in *dungeonInst, id EntityID) {
	if id == 0 {
		return
	}
	for _, p := range w.Players {
		if p.Instance == in.id {
			delete(p.door.outside, id)
			if p.door.backDoor == id {
				p.door.back = false
			}
		}
	}
}
