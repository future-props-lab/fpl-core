package tenants

import "github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"

// SourceAuthorizationDigest permits only the explicit installation control
// plane to identify a preparing import. It is not a completion proof and does
// not change CheckSourceImportGate or grant access to any account store.
// The provider must already hold its lifecycle lock and separately match the
// identity import receipt before opening that control plane.
func SourceAuthorizationDigest(root string) (string, error) {
	d, err := privatefile.OpenDirectory(root, "provisioning", false)
	if err != nil {
		return "", sourceImportInvalid()
	}
	defer d.Close()
	f, err := d.Open(sourceImportGateName, 4096)
	if err != nil {
		return "", sourceImportInvalid()
	}
	defer f.Close()
	var gate sourceImportGate
	if sourceImportRead(f, &gate) != nil || !validSourceImportGate(gate) {
		return "", sourceImportInvalid()
	}
	return gate.SourceSHA, nil
}
