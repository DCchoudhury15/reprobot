package server

// Live reports whether s hears finished jobs from the database.
func Live(s *Server) bool { return s.waits.isLive() }

// Waiting is the number of reports with requests waiting on them.
func Waiting(s *Server) int { return s.waits.waiting() }

// WaitParam is waitParam.
var WaitParam = waitParam
