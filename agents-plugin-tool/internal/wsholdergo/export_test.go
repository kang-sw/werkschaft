package wsholdergo

// Test-only aliases for the external darwin dashboard integration test, which
// cannot live in this package: wsdashboard imports holderhub, which imports it.
var (
	HolderBinaryForTest = holderBinary
	CleanupCoreForTest  = cleanupCore
)
