package client

import "context"

// LocalDesktopSession is available only to the explicit desktop assembly with
// a private installation proof. It never accepts a caller-selected account.
func (c *Client) LocalDesktopSession(ctx context.Context, bridge string) (Credentials, error) {
	var out Credentials
	err := c.invoke(ctx, "/v1/identity/desktop-session", map[string]string{"application_id": c.application, "bridge_token": bridge}, &out)
	return out, err
}
