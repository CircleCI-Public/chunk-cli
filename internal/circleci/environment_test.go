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
