package entity

// rigViewPass is the view's pass as tickLocked runs it.
func rigViewPass(w *World) { w.visibilityPassLocked(&w.chanCache) }
