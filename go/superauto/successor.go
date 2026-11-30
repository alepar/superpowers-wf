package superauto

// SuccessorPhaseIn reports the phase a successor run enters at for entry.
func SuccessorPhaseIn(entry, _ string) string {
	switch entry {
	case EntrySuperCode:
		return string(PhaseCode)
	case EntrySuperDesign, EntrySuperAuto:
		return string(PhaseDesign)
	default:
		return ""
	}
}
