package circleci

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
)

func TestCreateEnvironment(t *testing.T) {
	tests := []struct {
		name      string
		settings  EnvironmentSettings
		wantAttrs map[string]any
		wantRefs  map[string]any
	}{
		{
			name: "repo only sends neither context nor snapshot",
			settings: EnvironmentSettings{
				Name:  "widgets",
				Repos: []string{"acme/widgets"},
			},
			wantAttrs: map[string]any{
				"name":  "widgets",
				"repos": []any{"acme/widgets"},
			},
			wantRefs: map[string]any{
				"factory_factory": map[string]any{"id": "fac-1"},
			},
		},
		{
			name: "every setting",
			settings: EnvironmentSettings{
				Name:        "widgets",
				Repos:       []string{"acme/widgets"},
				Size:        "medium",
				ContextName: "secrets",
				SnapshotID:  "snap-1",
			},
			wantAttrs: map[string]any{
				"name":         "widgets",
				"repos":        []any{"acme/widgets"},
				"size":         "medium",
				"context_name": "secrets",
			},
			wantRefs: map[string]any{
				"factory_factory":  map[string]any{"id": "fac-1"},
				"sidecar_snapshot": map[string]any{"id": "snap-1"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes.NewFakeCircleCI()
			fake.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-1", Name: "acme"})
			fake.SetFactoryContexts("org-1", "secrets")
			srv := httptest.NewServer(fake)
			t.Cleanup(srv.Close)
			client := newTestClient(t, srv.URL)

			got, err := client.CreateEnvironment(context.Background(), "fac-1", tt.settings)

			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(got.Name, "widgets"))
			assert.Check(t, cmp.Equal(got.FactoryID, "fac-1"))
			assert.Check(t, cmp.Equal(got.OrgID, "org-1"))
			assert.Check(t, cmp.Equal(got.Size, tt.settings.Size))
			assert.Check(t, cmp.Equal(got.ContextName, tt.settings.ContextName))
			assert.Check(t, cmp.Equal(got.SnapshotID, tt.settings.SnapshotID))
			assert.Check(t, cmp.DeepEqual(got.Repos, tt.settings.Repos))
			assert.Check(t, !got.CreatedAt.IsZero())

			reqs := fake.Recorder.AllRequests()
			last := reqs[len(reqs)-1]
			assert.Check(t, cmp.Equal(last.Method, http.MethodPost))
			var body struct {
				Data struct {
					Attributes map[string]any `json:"attributes"`
					References map[string]any `json:"references"`
				} `json:"data"`
			}
			err = json.Unmarshal(last.Body, &body)
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(body.Data.Attributes, tt.wantAttrs))
			assert.Check(t, cmp.DeepEqual(body.Data.References, tt.wantRefs))
		})
	}

	t.Run("a taken name is a 409 status error", func(t *testing.T) {
		fake := fakes.NewFakeCircleCI()
		fake.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-1", Name: "acme"})
		fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "widgets", Repos: []string{"acme/widgets"}})
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		client := newTestClient(t, srv.URL)

		_, err := client.CreateEnvironment(context.Background(), "fac-1", EnvironmentSettings{Name: "widgets", Repos: []string{"acme/widgets"}})

		var se *StatusError
		assert.Assert(t, errors.As(err, &se), "err: %v", err)
		assert.Check(t, cmp.Equal(se.StatusCode, http.StatusConflict))
		assert.Check(t, cmp.Contains(se.ServerMessage, "exists"))
	})
}

func TestListEnvironments(t *testing.T) {
	t.Run("reads every page, newest first", func(t *testing.T) {
		fake := fakes.NewFakeCircleCI()
		fake.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-1", Name: "acme"})
		fake.FactoryPageSize = 2
		for _, n := range []string{"a", "b", "c"} {
			fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: n, Repos: []string{"acme/" + n}})
		}
		fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-2", Name: "other", Repos: []string{"acme/o"}})
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		client := newTestClient(t, srv.URL)

		got, err := client.ListEnvironments(context.Background(), "fac-1")

		assert.NilError(t, err)
		var names []string
		for _, e := range got {
			names = append(names, e.Name)
		}
		assert.Check(t, cmp.DeepEqual(names, []string{"c", "b", "a"}))
	})

	t.Run("none is an empty list", func(t *testing.T) {
		fake := fakes.NewFakeCircleCI()
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		client := newTestClient(t, srv.URL)

		got, err := client.ListEnvironments(context.Background(), "fac-1")

		assert.NilError(t, err)
		assert.Check(t, got != nil)
		assert.Check(t, cmp.Len(got, 0))
	})
}

func TestEnvironment(t *testing.T) {
	fake := fakes.NewFakeCircleCI()
	fake.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-1", Name: "acme"})
	id := fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "snap", SnapshotID: "snap-1"})
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := newTestClient(t, srv.URL)

	t.Run("reads one, repos never nil", func(t *testing.T) {
		got, err := client.Environment(context.Background(), id)

		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(got.SnapshotID, "snap-1"))
		assert.Check(t, got.Repos != nil)
		assert.Check(t, cmp.Len(got.Repos, 0))
	})

	t.Run("an unknown ID is a 404 status error", func(t *testing.T) {
		_, err := client.Environment(context.Background(), "00000000-0000-4000-8000-000000000099")

		var se *StatusError
		assert.Assert(t, errors.As(err, &se), "err: %v", err)
		assert.Check(t, cmp.Equal(se.StatusCode, http.StatusNotFound))
	})
}

func TestReplaceEnvironment(t *testing.T) {
	setup := func(t *testing.T) (*fakes.FakeCircleCI, *Client, Environment) {
		t.Helper()
		fake := fakes.NewFakeCircleCI()
		fake.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-1", Name: "acme"})
		fake.SetFactoryContexts("org-1", "secrets")
		fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "other", Repos: []string{"acme/o"}})
		id := fake.AddFactoryEnvironment(fakes.FactoryEnvironment{
			FactoryID: "fac-1", Name: "widgets", Repos: []string{"acme/widgets"}, Size: "medium", ContextName: "secrets",
		})
		srv := httptest.NewServer(fake)
		t.Cleanup(srv.Close)
		client := newTestClient(t, srv.URL)
		e, err := client.Environment(context.Background(), id)
		assert.NilError(t, err)
		return fake, client, *e
	}

	t.Run("replaces every setting and sends the factory", func(t *testing.T) {
		fake, client, e := setup(t)

		got, err := client.ReplaceEnvironment(context.Background(), e, EnvironmentSettings{
			Name: "gadgets", Repos: []string{"acme/gadgets"}, SnapshotID: "snap-1",
		})

		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(got.Name, "gadgets"))
		assert.Check(t, cmp.Equal(got.Size, ""))
		assert.Check(t, cmp.Equal(got.ContextName, ""))
		assert.Check(t, cmp.Equal(got.SnapshotID, "snap-1"))
		assert.Check(t, cmp.Equal(got.FactoryID, "fac-1"))
		reqs := fake.Recorder.AllRequests()
		last := reqs[len(reqs)-1]
		assert.Check(t, cmp.Equal(last.Method, http.MethodPut))
		assert.Check(t, cmp.Equal(last.URL.Path, "/api/v3/factory/environments/"+e.ID))
		var body struct {
			Data struct {
				Attributes map[string]any `json:"attributes"`
				References map[string]any `json:"references"`
			} `json:"data"`
		}
		err = json.Unmarshal(last.Body, &body)
		assert.NilError(t, err)
		assert.Check(t, cmp.DeepEqual(body.Data.Attributes, map[string]any{"name": "gadgets", "repos": []any{"acme/gadgets"}}))
		assert.Check(t, cmp.DeepEqual(body.Data.References, map[string]any{
			"factory_factory":  map[string]any{"id": "fac-1"},
			"sidecar_snapshot": map[string]any{"id": "snap-1"},
		}))
		stored := fake.FactoryEnvironments()
		assert.Check(t, cmp.Equal(stored[1].Name, "gadgets"))
		assert.Check(t, cmp.Equal(stored[1].ContextName, ""))
	})

	t.Run("another environment's name is a 409", func(t *testing.T) {
		_, client, e := setup(t)

		_, err := client.ReplaceEnvironment(context.Background(), e, EnvironmentSettings{Name: "other", Repos: []string{"acme/widgets"}})

		var se *StatusError
		assert.Assert(t, errors.As(err, &se), "err: %v", err)
		assert.Check(t, cmp.Equal(se.StatusCode, http.StatusConflict))
	})

	t.Run("an unknown context is a 404", func(t *testing.T) {
		_, client, e := setup(t)

		_, err := client.ReplaceEnvironment(context.Background(), e, EnvironmentSettings{Name: "widgets", Repos: []string{"acme/widgets"}, ContextName: "nope"})

		var se *StatusError
		assert.Assert(t, errors.As(err, &se), "err: %v", err)
		assert.Check(t, cmp.Equal(se.StatusCode, http.StatusNotFound))
	})

	t.Run("another factory's ID is a 400", func(t *testing.T) {
		_, client, e := setup(t)
		e.FactoryID = "fac-2"

		_, err := client.ReplaceEnvironment(context.Background(), e, EnvironmentSettings{Name: "widgets", Repos: []string{"acme/widgets"}})

		var se *StatusError
		assert.Assert(t, errors.As(err, &se), "err: %v", err)
		assert.Check(t, cmp.Equal(se.StatusCode, http.StatusBadRequest))
	})
}

func TestDeleteEnvironment(t *testing.T) {
	const unknown = "00000000-0000-4000-8000-000000000099"
	tests := []struct {
		name       string
		setup      func(fake *fakes.FakeCircleCI, id string)
		id         string // "" is the environment's own
		wantStatus int    // 0 is success
		wantNotAuz bool
	}{
		{
			name: "deletes it",
		},
		{
			name:       "unknown is a 404",
			id:         unknown,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "in use is a 409",
			setup:      func(fake *fakes.FakeCircleCI, id string) { fake.SetFactoryEnvironmentInUse(id) },
			wantStatus: http.StatusConflict,
		},
		{
			name:       "forbidden is not authorized",
			setup:      func(fake *fakes.FakeCircleCI, _ string) { fake.SetFactoryEnvironmentDeleteForbidden(true) },
			wantNotAuz: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes.NewFakeCircleCI()
			id := fake.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "widgets", Repos: []string{"acme/widgets"}})
			if tt.setup != nil {
				tt.setup(fake, id)
			}
			srv := httptest.NewServer(fake)
			t.Cleanup(srv.Close)
			client := newTestClient(t, srv.URL)
			target := id
			if tt.id != "" {
				target = tt.id
			}

			err := client.DeleteEnvironment(context.Background(), target)

			switch {
			case tt.wantNotAuz:
				assert.Check(t, cmp.ErrorIs(err, ErrNotAuthorized))
				assert.Check(t, cmp.Len(fake.FactoryEnvironments(), 1))
			case tt.wantStatus != 0:
				var se *StatusError
				assert.Assert(t, errors.As(err, &se), "err: %v", err)
				assert.Check(t, cmp.Equal(se.StatusCode, tt.wantStatus))
				assert.Check(t, cmp.Len(fake.FactoryEnvironments(), 1))
			default:
				assert.NilError(t, err)
				assert.Check(t, cmp.Len(fake.FactoryEnvironments(), 0))
			}
		})
	}
}
