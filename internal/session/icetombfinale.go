package session

// Ready is opt-in and specific to the verified v1 film. Clients advertise
// again on a fresh offer. A legacy client cannot hold a raid open.
func (s *Session) AcceptIcetombFinale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.icetombFinale = s.cutscenes
}

func (s *Session) IcetombFinaleReady() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.icetombFinale
}
