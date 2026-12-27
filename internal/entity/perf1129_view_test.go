package entity

// rigViewPass is the view's pass and the channels' as tickLocked runs them,
// every session's turn.
func rigViewPass(w *World) {
	w.viewTablesLocked(func(*Player, *VisibilityState) bool { return true })
	w.entityChannelSyncSystem()
}
