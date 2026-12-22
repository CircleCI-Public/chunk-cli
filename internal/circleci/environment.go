package circleci

import (
	"context"
	"net/http"
	"time"

	hc "github.com/CircleCI-Public/chunk-cli/internal/httpcl"
)

// Environment is a factory environment, as /api/v3/factory/environments serves it.
type Environment struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	FactoryID   string    `json:"factory_id"`
	OrgID       string    `json:"org_id"`
	Repos       []string  `json:"repos"`
	Size        string    `json:"size"`
	ContextName string    `json:"context_name"`
	SnapshotID  string    `json:"snapshot_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// EnvironmentSettings are what a create or replace sets; "" and nil mean none.
type EnvironmentSettings struct {
	Name, ContextName, SnapshotID, Size string
	Repos                               []string
}

type environmentAttrs struct {
	Name        string    `json:"name"`
	ContextName string    `json:"context_name,omitempty"`
	Repos       []string  `json:"repos"`
	Size        string    `json:"size,omitempty"`
	CreatedAt   time.Time `json:"created_at,omitzero"`
	UpdatedAt   time.Time `json:"updated_at,omitzero"`
}

type environmentRefs struct {
	FactoryFactory  v3Ref  `json:"factory_factory"`
	SidecarSnapshot *v3Ref `json:"sidecar_snapshot,omitempty"`
	Org             *v3Ref `json:"org,omitempty"`
}

// environmentWire is an environment as an entity of a response.
type environmentWire struct {
	ID         string           `json:"id"`
	Attributes environmentAttrs `json:"attributes"`
	References environmentRefs  `json:"references"`
}

func (w environmentWire) environment() Environment {
	repos := w.Attributes.Repos
	if repos == nil {
		repos = []string{}
	}
	e := Environment{
		ID:          w.ID,
		Name:        w.Attributes.Name,
		FactoryID:   w.References.FactoryFactory.ID,
		Repos:       repos,
		Size:        w.Attributes.Size,
		ContextName: w.Attributes.ContextName,
		CreatedAt:   w.Attributes.CreatedAt,
		UpdatedAt:   w.Attributes.UpdatedAt,
	}
	if w.References.Org != nil {
		e.OrgID = w.References.Org.ID
	}
	if w.References.SidecarSnapshot != nil {
		e.SnapshotID = w.References.SidecarSnapshot.ID
	}
	return e
}

// environmentBody is the request body that creates an environment in factory
// factoryID with settings s.
func environmentBody(factoryID string, s EnvironmentSettings) v3Envelope {
	refs := environmentRefs{FactoryFactory: v3Ref{ID: factoryID}}
	if s.SnapshotID != "" {
		refs.SidecarSnapshot = &v3Ref{ID: s.SnapshotID}
	}
	return v3Envelope{Data: v3DataEntity{
		Attributes: environmentAttrs{Name: s.Name, ContextName: s.ContextName, Repos: s.Repos, Size: s.Size},
		References: refs,
	}}
}

// CreateEnvironment creates an environment in factory factoryID with settings s.
func (c *Client) CreateEnvironment(ctx context.Context, factoryID string, s EnvironmentSettings) (*Environment, error) {
	var resp struct {
		Data environmentWire `json:"data"`
	}
	_, err := c.cl.Call(ctx, hc.NewRequest(http.MethodPost, "/api/v3/factory/environments",
		hc.Body(environmentBody(factoryID, s)),
		hc.JSONDecoder(&resp),
	))
	if err != nil {
		return nil, mapErr("create environment", err)
	}
	e := resp.Data.environment()
	return &e, nil
}

// ListEnvironments lists every environment of factory factoryID, newest first,
// reading every page.
func (c *Client) ListEnvironments(ctx context.Context, factoryID string) ([]Environment, error) {
	var out []Environment
	var cursor string
	for pages := 1; ; pages++ {
		var page struct {
			Data []environmentWire `json:"data"`
			Page v3Page            `json:"page"`
		}
		opts := []func(*hc.Request){
			hc.QueryParam("filter[factory_id]", factoryID),
			hc.JSONDecoder(&page),
		}
		if cursor != "" {
			opts = append(opts, hc.QueryParam("page[cursor]", cursor))
		}
		_, err := c.cl.Call(ctx, hc.NewRequest(http.MethodGet, "/api/v3/factory/environments", opts...))
		if err != nil {
			return nil, mapErr("list environments", err)
		}
		for _, item := range page.Data {
			out = append(out, item.environment())
		}
		next, err := nextCursor(cursor, page.Page, pages)
		if err != nil {
			return nil, err
		}
		if next == "" {
			if out == nil {
				out = []Environment{}
			}
			return out, nil
		}
		cursor = next
	}
}

// Environment fetches the environment with ID id.
func (c *Client) Environment(ctx context.Context, id string) (*Environment, error) {
	var resp struct {
		Data environmentWire `json:"data"`
	}
	_, err := c.cl.Call(ctx, hc.NewRequest(http.MethodGet, "/api/v3/factory/environments/%s",
		hc.RouteParams(id),
		hc.JSONDecoder(&resp),
	))
	if err != nil {
		return nil, mapErr("get environment", err)
	}
	e := resp.Data.environment()
	return &e, nil
}

// ReplaceEnvironment replaces every setting of environment e with s: what s
// leaves empty is cleared. The request carries e's own factory.
func (c *Client) ReplaceEnvironment(ctx context.Context, e Environment, s EnvironmentSettings) (*Environment, error) {
	var resp struct {
		Data environmentWire `json:"data"`
	}
	_, err := c.cl.Call(ctx, hc.NewRequest(http.MethodPut, "/api/v3/factory/environments/%s",
		hc.RouteParams(e.ID),
		hc.Body(environmentBody(e.FactoryID, s)),
		hc.JSONDecoder(&resp),
	))
	if err != nil {
		return nil, mapErr("replace environment", err)
	}
	out := resp.Data.environment()
	return &out, nil
}

// DeleteEnvironment deletes environment id (a 204). One a plan's sidecar was made
// from is a conflict (409).
func (c *Client) DeleteEnvironment(ctx context.Context, id string) error {
	_, err := c.cl.Call(ctx, hc.NewRequest(http.MethodDelete, "/api/v3/factory/environments/%s",
		hc.RouteParams(id),
	))
	if err != nil {
		return mapErr("delete environment", err)
	}
	return nil
}
