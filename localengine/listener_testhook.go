package localengine

// CloseListenerForTest simulates an unexpected listener failure without
// initiating the server's normal shutdown.
func (s *Server) CloseListenerForTest() error {
	return s.listener.Close()
}
