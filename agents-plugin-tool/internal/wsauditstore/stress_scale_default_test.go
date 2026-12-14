//go:build !heavy

package wsauditstore

// defaultStress sizes the stress fixtures that keep their original test name
// in the default lane (their sleep sites are pinned by function in the
// testwait baseline): quarter scale here, full scale under -tags heavy.
var defaultStress = fastStress
