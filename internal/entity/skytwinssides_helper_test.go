package entity

// skyTwinsPastGates puts both twins past their run home at 75%, with no sides:
// for the tests of what came before it (skytwinssides.go).
func skyTwinsPastGates(f *skyTwinsFight) {
	f.phase.stage = [2]skyTwinStage{twinBack, twinBack}
}
