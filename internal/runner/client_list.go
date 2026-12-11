package runner

import (
	"context"
	"net/http"
)

// List is container.list: every container and note the runner has, and the memory budget they are counted against.
func (c *Client) List(ctx context.Context) (Listing, error) {
	var listing Listing
	err := c.json(ctx, http.MethodGet, "/v1/containers", nil, &listing)
	return listing, err
}
