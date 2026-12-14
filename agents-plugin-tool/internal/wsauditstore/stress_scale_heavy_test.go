//go:build heavy

package wsauditstore

// defaultStress runs the in-place stress fixtures at full scale in the heavy
// lane; see stress_scale_default_test.go.
var defaultStress = fullStress
