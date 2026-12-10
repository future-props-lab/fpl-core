package client

import "context"

func (c *Client) ReauthenticateApplication(ctx context.Context, session, password string) error {
	return c.invoke(ctx, "/v1/identity/application-reauth", map[string]string{"application_id": c.application, "session": session, "password": password}, nil)
}
