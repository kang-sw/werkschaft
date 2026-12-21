package wsdashboard

// ExtMailArchiveDBPathKey is the optional absolute path to the dedicated
// local mail archive database file. It is a machine-local setting: only the
// global value applies, and a change takes effect at the next daemon start.
// The daemon never copies the archive automatically; relocating existing
// history is a manual move that is safe only after a successful WAL
// checkpoint and a clean archive close are verified.
const ExtMailArchiveDBPathKey = "dashboard.ext_mail_archive_db_path"
