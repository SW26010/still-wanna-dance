//go:build !windows

package console

func platformDiagnosticProbes(diagnosticRange, diagnosticTargets) map[string]diagnosticProbe {
	return make(map[string]diagnosticProbe)
}
