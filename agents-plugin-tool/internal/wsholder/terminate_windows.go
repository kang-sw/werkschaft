package wsholder

import "errors"

// Hidden Windows pipe children cannot receive TERM. Killing their controller
// closes its named KILL_ON_JOB_CLOSE domain; the dead-domain reaper releases it.
func terminateHolder(int) error { return errors.New("Windows holders require a job/tree stop") }
