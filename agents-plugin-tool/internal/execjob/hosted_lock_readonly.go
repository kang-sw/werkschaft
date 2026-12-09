package execjob

// CheckRemoteReadOnly refuses read-only remote exec.locked launches until
// read-only policy is enforced on the target host.
func CheckRemoteReadOnly(req *HostedLaunch, reach Reach) error {
	if req != nil && req.Lock != nil {
		if len(req.Lock.Sync) > 0 {
			return refuse("remote sync_dirs is not permitted in read-only mode")
		}
		if len(req.Lock.Fetch) > 0 || req.Lock.FetchDest != "" {
			return refuse("remote fetch_paths is not permitted in read-only mode")
		}
	}
	if req != nil && len(req.Env) > 0 {
		return refuse("an environment override (env) can run programs")
	}
	return refuse("remote exec.locked launches are disabled in read-only mode until target-enforced read-only policy is supported")
}
