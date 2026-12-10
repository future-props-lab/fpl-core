package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) FileLibraryPage(ctx context.Context, session string, q protocol.LibraryQuery) (protocol.LibraryPage, error) {
	var out protocol.LibraryPage
	err := c.call(ctx, session, "file-library.page", q, &out)
	return out, err
}
func (c *Client) FileLibraryFolders(ctx context.Context, session string) ([]protocol.LibraryFolder, error) {
	var out struct {
		Items []protocol.LibraryFolder `json:"items"`
	}
	err := c.call(ctx, session, "file-library.folders", struct{}{}, &out)
	return out.Items, err
}

func (c *Client) FileLibraryEntry(ctx context.Context, session, id string) (protocol.LibraryEntry, error) {
	var out protocol.LibraryEntry
	err := c.call(ctx, session, "file-library.entry", map[string]string{"id": id}, &out)
	return out, err
}

func (c *Client) FileLibraryContent(ctx context.Context, session, id string) (protocol.LibraryContent, error) {
	var out protocol.LibraryContent
	err := c.call(ctx, session, "file-library.content", map[string]string{"id": id}, &out)
	return out, err
}
