package entity

// InspectView is whether p may look at them's worn gear (handlers/inspect.go,
// Heirloom petition 4854), and them's name as shown: them in p's world within
// reach, never a hidden GM. anon: in sight, but anonymous (anon.go) and not p
// itself, so its gear is not to be told. Takes the world's lock.
func (w *World) InspectView(p, them *Player, reach float32) (name string, anon, ok bool) {
	if p == nil || them == nil {
		return "", false, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if them.GMHidden || them.World != p.World || distXZ(p.X, p.Z, them.X, them.Z) > reach {
		return "", false, false
	}
	return them.Name, them != p && w.social.anon[them.CharServerID], true
}
