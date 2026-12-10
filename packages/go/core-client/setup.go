package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// VerifyInstallation validates an application-bound bridge without borrowing a
// user session. This proof cannot be used for ordinary browser settings.
func (c *Client) VerifyInstallation(ctx context.Context, account, origin, bridge string) (protocol.InstallationBinding, error) {
	var out protocol.InstallationBinding
	err := c.invoke(ctx, "/v1/identity/installation", protocol.InstallationProof{ApplicationID: c.application, AccountID: account, ApplicationOrigin: origin, BridgeToken: bridge}, &out)
	return out, err
}
