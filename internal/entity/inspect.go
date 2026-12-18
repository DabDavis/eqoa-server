package entity

// InspectView is whether p may look at them's worn gear (handlers/inspect.go,
// Heirloom petition 4854), and them's name as shown: them in p's world within
// reach, never a hidden GM. Takes the world's lock.
func (w *World) InspectView(p, them *Player, reach float32) (name string, ok bool) {
	if p == nil || them == nil {
		return "", false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if them.GMHidden || them.World != p.World || distXZ(p.X, p.Z, them.X, them.Z) > reach {
		return "", false
	}
	return them.Name, true
}
