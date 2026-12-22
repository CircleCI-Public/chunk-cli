package fakes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// environmentSizes are the sizes factory accepts for an environment.
var environmentSizes = []string{"small", "medium", "large", "xlarge", "2xlarge"}

// FactoryEnvironment is an environment the fake keeps, as a test adds it with
// AddFactoryEnvironment or the CLI creates it.
type FactoryEnvironment struct {
	ID, FactoryID, Name, ContextName, SnapshotID, Size string
	Repos                                              []string
	createdAt, updatedAt                               time.Time
}

// AddFactoryEnvironment adds e to the environments the fake serves and returns
// its ID, a new UUID when e.ID is "".
func (f *FakeCircleCI) AddFactoryEnvironment(e FactoryEnvironment) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	e.createdAt, e.updatedAt = now, now
	e.Repos = slices.Clone(e.Repos)
	f.factoryEnvironments = append(f.factoryEnvironments, e)
	return e.ID
}

// FactoryEnvironments returns a copy of the environments the fake keeps, in
// creation order.
func (f *FakeCircleCI) FactoryEnvironments() []FactoryEnvironment {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := slices.Clone(f.factoryEnvironments)
	for i := range out {
		out[i].Repos = slices.Clone(out[i].Repos)
	}
	return out
}

// SetFactoryContexts sets the context names the user can view in org orgID.
func (f *FakeCircleCI) SetFactoryContexts(orgID string, names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryContexts == nil {
		f.factoryContexts = map[string][]string{}
	}
	f.factoryContexts[orgID] = slices.Clone(names)
}

func environmentEntity(e FactoryEnvironment, orgID string) gin.H {
	attrs := gin.H{
		"name":         e.Name,
		"context_name": e.ContextName,
		"repos":        append([]string{}, e.Repos...),
		"created_at":   e.createdAt.Format(time.RFC3339),
		"updated_at":   e.updatedAt.Format(time.RFC3339),
	}
	if e.Size != "" {
		attrs["size"] = e.Size
	}
	refs := gin.H{
		"factory_factory": gin.H{"id": e.FactoryID},
		"org":             gin.H{"id": orgID},
		"user":            gin.H{"id": "fake-user"},
	}
	if e.SnapshotID != "" {
		refs["sidecar_snapshot"] = gin.H{"id": e.SnapshotID}
	}
	return gin.H{"id": e.ID, "attributes": attrs, "references": refs}
}

// factoryOrg is the org of factory id, "" when there is no such factory. f.mu
// must be held.
func (f *FakeCircleCI) factoryOrg(id string) (string, bool) {
	for _, fa := range f.factories {
		if fa.ID == id {
			return fa.OrgID, true
		}
	}
	return "", false
}

func (f *FakeCircleCI) handleCreateEnvironment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				Name        string   `json:"name"`
				ContextName string   `json:"context_name"`
				Repos       []string `json:"repos"`
				Size        string   `json:"size"`
			} `json:"attributes"`
			References struct {
				FactoryFactory  *v3RefBody `json:"factory_factory"`
				SidecarSnapshot *v3RefBody `json:"sidecar_snapshot"`
			} `json:"references"`
		} `json:"data"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		factoryError(c, http.StatusBadRequest, "bad request body: "+err.Error())
		return
	}
	e, ok := environmentFromBody(c, body.Data.Attributes.Name, body.Data.Attributes.Size,
		body.Data.Attributes.Repos, body.Data.References.SidecarSnapshot)
	if !ok {
		return
	}
	e.ContextName = body.Data.Attributes.ContextName
	ff := body.Data.References.FactoryFactory
	if ff == nil || ff.ID == "" {
		factoryError(c, http.StatusBadRequest, "factory_factory is required")
		return
	}
	e.FactoryID = ff.ID

	f.mu.Lock()
	defer f.mu.Unlock()
	orgID, found := f.factoryOrg(e.FactoryID)
	if !found {
		factoryError(c, http.StatusNotFound, "factory not found")
		return
	}
	if e.ContextName != "" && !slices.Contains(f.factoryContexts[orgID], e.ContextName) {
		factoryError(c, http.StatusNotFound, "no such context")
		return
	}
	if f.environmentNameTaken(e.FactoryID, e.Name, "") {
		factoryError(c, http.StatusConflict, "an environment of that name exists in the factory")
		return
	}
	e.ID = uuid.NewString()
	now := time.Now().UTC()
	e.createdAt, e.updatedAt = now, now
	f.factoryEnvironments = append(f.factoryEnvironments, e)
	c.JSON(http.StatusCreated, gin.H{"data": environmentEntity(e, orgID)})
}

// v3RefBody is a reference in a request body.
type v3RefBody struct {
	ID string `json:"id"`
}

// environmentFromBody validates what create and replace share, answering 400
// for the handler when it is wrong.
func environmentFromBody(c *gin.Context, name, size string, repos []string, snapshot *v3RefBody) (FactoryEnvironment, bool) {
	e := FactoryEnvironment{Name: strings.TrimSpace(name), Size: size, Repos: repos}
	if snapshot != nil {
		e.SnapshotID = snapshot.ID
	}
	switch {
	case e.Name == "":
		factoryError(c, http.StatusBadRequest, "name is required")
	case len(repos) > 1:
		factoryError(c, http.StatusBadRequest, "at most one repo")
	case size != "" && !slices.Contains(environmentSizes, size):
		factoryError(c, http.StatusBadRequest, fmt.Sprintf("size must be one of %s", strings.Join(environmentSizes, ", ")))
	case len(repos) == 0 && e.SnapshotID == "":
		factoryError(c, http.StatusBadRequest, "an environment needs a repo or a snapshot")
	default:
		return e, true
	}
	return e, false
}

// environmentNameTaken is whether factory has an environment named name other
// than the one with ID except. f.mu must be held.
func (f *FakeCircleCI) environmentNameTaken(factoryID, name, except string) bool {
	return slices.ContainsFunc(f.factoryEnvironments, func(o FactoryEnvironment) bool {
		return o.FactoryID == factoryID && o.Name == name && o.ID != except
	})
}

func (f *FakeCircleCI) handleListEnvironments(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	factoryID := c.Query("filter[factory_id]")
	if factoryID == "" {
		factoryError(c, http.StatusBadRequest, "filter[factory_id] is required")
		return
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	orgID, _ := f.factoryOrg(factoryID)
	var listed []FactoryEnvironment // newest first
	for _, e := range slices.Backward(f.factoryEnvironments) {
		if e.FactoryID == factoryID {
			listed = append(listed, e)
		}
	}
	end := min(after+f.pageSize(), len(listed))
	items := []gin.H{}
	for _, e := range listed[min(after, len(listed)):end] {
		items = append(items, environmentEntity(e, orgID))
	}
	resp := gin.H{"data": items}
	if end < len(listed) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}

// environment returns the environment c's :id names, answering for the handler
// when :id is not a UUID or there is none. f.mu must be held.
func (f *FakeCircleCI) environment(c *gin.Context) (int, bool) {
	id, ok := pathID(c)
	if !ok {
		return 0, false
	}
	i := slices.IndexFunc(f.factoryEnvironments, func(e FactoryEnvironment) bool { return e.ID == id })
	if i < 0 {
		factoryError(c, http.StatusNotFound, "environment not found")
		return 0, false
	}
	return i, true
}

func (f *FakeCircleCI) handleGetEnvironment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	i, ok := f.environment(c)
	if !ok {
		return
	}
	e := f.factoryEnvironments[i]
	orgID, _ := f.factoryOrg(e.FactoryID)
	c.JSON(http.StatusOK, gin.H{"data": environmentEntity(e, orgID)})
}

// SetFactoryEnvironmentInUse makes deleting the environment with ID id a 409,
// as when a plan's sidecar was made from it.
func (f *FakeCircleCI) SetFactoryEnvironmentInUse(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryEnvironmentsInUse == nil {
		f.factoryEnvironmentsInUse = map[string]bool{}
	}
	f.factoryEnvironmentsInUse[id] = true
}

// SetFactoryEnvironmentDeleteForbidden makes every environment delete a 403,
// as for a user without manage-org-access.
func (f *FakeCircleCI) SetFactoryEnvironmentDeleteForbidden(forbidden bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.factoryEnvironmentDeleteForbidden = forbidden
}

// handleReplaceEnvironment replaces every setting of the environment, as
// create validates them; omitted ones are cleared.
func (f *FakeCircleCI) handleReplaceEnvironment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				Name        string   `json:"name"`
				ContextName string   `json:"context_name"`
				Repos       []string `json:"repos"`
				Size        string   `json:"size"`
			} `json:"attributes"`
			References struct {
				FactoryFactory  *v3RefBody `json:"factory_factory"`
				SidecarSnapshot *v3RefBody `json:"sidecar_snapshot"`
			} `json:"references"`
		} `json:"data"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		factoryError(c, http.StatusBadRequest, "bad request body: "+err.Error())
		return
	}
	e, ok := environmentFromBody(c, body.Data.Attributes.Name, body.Data.Attributes.Size,
		body.Data.Attributes.Repos, body.Data.References.SidecarSnapshot)
	if !ok {
		return
	}
	e.ContextName = body.Data.Attributes.ContextName

	f.mu.Lock()
	defer f.mu.Unlock()
	i, ok := f.environment(c)
	if !ok {
		return
	}
	old := f.factoryEnvironments[i]
	if ff := body.Data.References.FactoryFactory; ff != nil && ff.ID != old.FactoryID {
		factoryError(c, http.StatusBadRequest, "factory_factory is not the environment's own")
		return
	}
	orgID, _ := f.factoryOrg(old.FactoryID)
	if e.ContextName != "" && !slices.Contains(f.factoryContexts[orgID], e.ContextName) {
		factoryError(c, http.StatusNotFound, "no such context")
		return
	}
	if f.environmentNameTaken(old.FactoryID, e.Name, old.ID) {
		factoryError(c, http.StatusConflict, "an environment of that name exists in the factory")
		return
	}
	e.ID, e.FactoryID, e.createdAt, e.updatedAt = old.ID, old.FactoryID, old.createdAt, time.Now().UTC()
	f.factoryEnvironments[i] = e
	c.JSON(http.StatusOK, gin.H{"data": environmentEntity(e, orgID)})
}

func (f *FakeCircleCI) handleDeleteEnvironment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryEnvironmentDeleteForbidden {
		factoryError(c, http.StatusForbidden, "forbidden")
		return
	}
	i, ok := f.environment(c)
	if !ok {
		return
	}
	id := f.factoryEnvironments[i].ID
	if f.factoryEnvironmentsInUse[id] {
		factoryError(c, http.StatusConflict, "environment is in use")
		return
	}
	f.factoryEnvironments = slices.Delete(f.factoryEnvironments, i, i+1)
	c.Status(http.StatusNoContent)
}
