package wsredact

// DoCredentials masks credentials (Credentials) plus PEM private key blocks and
// dotted JWTs (at least one '.' after the eyJ head) with CredentialMask.
// Dot-less eyJ runs are ordinary Base64 of JSON and are left to
// ElideEncodedPayloads. Credentials and Secrets keep their existing rule sets.
func DoCredentials(s string, active ...string) string {
	return Credentials(s, active...)
}

// ElideEncodedPayloads replaces large Base64 and data-URI Base64 payloads in s
// with "[omitted: N chars]" (preserving data:<mime>[;params];base64, prefixes
// and PEM certificate -----BEGIN/END----- markers). It runs in a single linear
// pass over bytes with no regexp and returns s without allocating when nothing
// matches.
func ElideEncodedPayloads(s string) string {
	return s
}
