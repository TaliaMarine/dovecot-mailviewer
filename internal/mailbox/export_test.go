package mailbox

// Test-only access to the unexported token helpers, so the tests can make a link for a URL of their choosing (for
// example a local image server) and tamper with it. This file is compiled into tests only.

func (s *Service) ImageLink(userID int64, remote string) (string, bool) {
	return s.imageLink(userID, remote)
}
