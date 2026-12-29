//go:build !darwin && !linux

package setup

func newTLSMaterialFiles(state *PrivateState) (tlsMaterialFiles, error) {
	return portableMaterialFiles(state)
}
