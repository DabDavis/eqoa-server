package entity

// This identifies a future, separately placed NPC. No world or instance
// recipe spawns her. The Red Queen is never an infusion vendor.
const BlueQueenName = "The Blue Queen"
const BlueQueenModel uint32 = 0xE7FA3701

func (w *World) NearBlueQueen(p *Player, id EntityID, reach float32) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n := w.NPCs[id]
	if p == nil || w.Players[p.ServerID] != p || p.IsDead() || n == nil || n.Dead ||
		n.Name != BlueQueenName || uint32(n.ModelID) != BlueQueenModel ||
		p.Instance != n.Instance || p.World != n.World {
		return false
	}
	dx, dz := p.X-n.X, p.Z-n.Z
	return dx*dx+dz*dz <= reach*reach
}
