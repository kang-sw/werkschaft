package execjob

// CheckRemoteReadOnly applies the same syntactic program and shell policy as
// local read-only launches, without resolving target executables on this host.
func CheckRemoteReadOnly(req *HostedLaunch, reach Reach) error {
	if len(req.Env) > 0 {
		return refuse("an environment override (env) can run programs")
	}
	if req.Lock.Shell {
		segs, err := parseReadOnlyLine(req.Command)
		if err != nil {
			return err
		}
		for _, seg := range segs {
			argv := make([]string, len(seg.words))
			for i, w := range seg.words {
				argv[i] = w.text
			}
			if assignmentWord.MatchString(argv[0]) {
				return refuse("variable assignment before the command: %q", argv[0])
			}
			if err := checkReadOnlyArgvReach(argv, reach.Programs); err != nil {
				return err
			}
			req.requestedPrograms = append(req.requestedPrograms, argv[0])
		}
	} else {
		if err := checkReadOnlyArgvReach(req.Argv, reach.Programs); err != nil {
			return err
		}
		req.requestedPrograms = []string{req.Argv[0]}
	}
	req.ReadOnly = true
	req.Environ = readOnlyEnvironment(req.Environ)
	return nil
}
