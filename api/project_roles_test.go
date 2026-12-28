package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/semaphoreui/semaphore/api/helpers"
	"github.com/semaphoreui/semaphore/db"
	"github.com/semaphoreui/semaphore/services/audit"
	"github.com/semaphoreui/semaphore/services/audit/audittest"
	"github.com/semaphoreui/semaphore/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// projectRolesFixture is one project with two templates and a team that may see and run only "app".
type projectRolesFixture struct {
	store                             db.Store
	router                            http.Handler
	project                           db.Project
	app, proxmox                      db.Template
	proxmoxTask                       db.Task
	owner, manager, teammate, outside db.User
	team                              db.Role
}

func newProjectRolesFixture(t *testing.T) projectRolesFixture {
	t.Helper()
	store := setupSessionTest(t)
	util.Config.Debugging = &util.DebuggingConfig{}
	util.Config.Subscription = &util.SubscriptionConfig{}
	util.Config.TmpPath = t.TempDir()

	f := projectRolesFixture{store: store}
	f.router = Route(store, fakeGlobalRoleStore{permissions: map[int]db.GlobalPermission{}}, nil, nil, fakeRoleMappingStore{},
		nil, poolWithTasks(), nil, nil, nil, nil, nil, nil, nil, noLicense{}, nil, nil, nil, nil)

	var err error
	f.project, err = store.CreateProject(db.Project{Name: "infra"})
	require.NoError(t, err)
	key, err := store.CreateAccessKey(db.AccessKey{ProjectID: &f.project.ID, Type: db.AccessKeyNone})
	require.NoError(t, err)
	repo, err := store.CreateRepository(db.Repository{ProjectID: f.project.ID, SSHKeyID: key.ID, Name: "r", GitURL: "git@example.com:r", GitBranch: "main"})
	require.NoError(t, err)
	inventory, err := store.CreateInventory(db.Inventory{ProjectID: f.project.ID})
	require.NoError(t, err)

	template := func(name string) db.Template {
		tpl, err := store.CreateTemplate(db.Template{Name: name, Playbook: name + ".yml", ProjectID: f.project.ID,
			RepositoryID: repo.ID, InventoryID: &inventory.ID, SurveyVars: []db.SurveyVar{{Name: "version", Title: "Version"}}})
		require.NoError(t, err)
		return tpl
	}
	f.app, f.proxmox = template("app"), template("proxmox")
	f.proxmoxTask, err = store.CreateTask(db.Task{ProjectID: f.project.ID, TemplateID: f.proxmox.ID}, 0)
	require.NoError(t, err)

	f.team, err = store.CreateRole(db.Role{Slug: "team-app", Name: "Team App", ProjectID: &f.project.ID})
	require.NoError(t, err)
	_, err = store.CreateTemplateRole(db.TemplateRolePerm{ProjectID: f.project.ID, TemplateID: f.app.ID, RoleID: f.team.ID,
		Permissions: db.CanReadProject | db.CanRunProjectTasks})
	require.NoError(t, err)

	member := func(name string, roleID int) db.User {
		user := createUserOptionsTestUser(t, store, name)
		require.NoError(t, store.CreateProjectUser(f.project.ID, user.ID, []int{roleID}))
		return user
	}
	builtin := func(slug db.ProjectUserRole) int {
		role, err := store.GetProjectOrSharedRoleBySlug(f.project.ID, string(slug))
		require.NoError(t, err)
		return role.ID
	}
	f.owner = member("owner", builtin(db.ProjectOwner))
	f.manager = member("manager", builtin(db.ProjectManager))
	f.teammate = member("teammate", f.team.ID)
	f.outside = createUserOptionsTestUser(t, store, "outside")
	return f
}

// path puts the request under the project of the fixture.
func (f projectRolesFixture) path(suffix string) string {
	return "/api/project/" + strconv.Itoa(f.project.ID) + suffix
}

func (f projectRolesFixture) send(t *testing.T, actor db.User, method, path, body string) (*httptest.ResponseRecorder, *audittest.Recorder) {
	t.Helper()
	r := httptest.NewRequest(method, path, bytesReader(body))
	r = addSessionCookie(t, f.store, r, actor, db.SessionVerificationNone)
	r = helpers.SetContextValue(r, "store", f.store)
	r, rec := withAuditRecorder(r)
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w, rec
}

func TestProjectRoles_OwnerManagesThem(t *testing.T) {
	f := newProjectRolesFixture(t)

	w, rec := f.send(t, f.owner, http.MethodPost, f.path("/roles"),
		`{"slug":"support","name":"Support","permissions":0,"project_id":999}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var created db.Role
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotNil(t, created.ProjectID)
	assert.Equal(t, f.project.ID, *created.ProjectID, "the project comes from the URL")
	assert.Equal(t, audit.TargetProjectRoleDefinition, onlyEvent(t, rec, audit.IAMProjectRoleDefinitionCreate).Event.Target.Type)

	w, rec = f.send(t, f.owner, http.MethodPut, f.path("/roles/support"), `{"slug":"owner","name":"Help desk","permissions":128}`)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	onlyEvent(t, rec, audit.IAMProjectRoleDefinitionUpdate)
	stored, err := f.store.GetProjectRole(f.project.ID, "support")
	require.NoError(t, err)
	assert.Equal(t, "Help desk", stored.Name)
	assert.Equal(t, db.CanReadProject, stored.Permissions)

	w, _ = f.send(t, f.owner, http.MethodGet, f.path("/roles/all"), "")
	require.Equal(t, http.StatusOK, w.Code)
	var roles []db.Role
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &roles))
	slugs := []string{}
	for _, role := range roles {
		slugs = append(slugs, role.Slug)
	}
	assert.ElementsMatch(t, []string{"owner", "manager", "task_runner", "guest", "support", "team-app"}, slugs)

	w, rec = f.send(t, f.owner, http.MethodDelete, f.path("/roles/support"), "")
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	onlyEvent(t, rec, audit.IAMProjectRoleDefinitionDelete)
}

func TestProjectRoles_Rejected(t *testing.T) {
	f := newProjectRolesFixture(t)
	tests := []struct {
		name, method, path, body string
		status                   int
	}{
		{"built-in slug", http.MethodPost, "/roles", `{"slug":"owner","name":"x"}`, http.StatusBadRequest},
		{"taken slug", http.MethodPost, "/roles", `{"slug":"team-app","name":"x"}`, http.StatusBadRequest},
		{"no name", http.MethodPost, "/roles", `{"slug":"x","name":""}`, http.StatusBadRequest},
		{"unknown bit", http.MethodPost, "/roles", `{"slug":"x","name":"x","permissions":4096}`, http.StatusBadRequest},
		{"unknown bit on update", http.MethodPut, "/roles/team-app", `{"name":"x","permissions":4096}`, http.StatusBadRequest},
		{"built-in role cannot change", http.MethodPut, "/roles/guest", `{"name":"x","permissions":15}`, http.StatusNotFound},
		{"built-in role cannot go", http.MethodDelete, "/roles/guest?force=true", "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := f.send(t, f.owner, tt.method, f.path(tt.path), tt.body)
			assert.Equal(t, tt.status, w.Code, w.Body.String())
		})
	}

	other, err := f.store.CreateProject(db.Project{Name: "other"})
	require.NoError(t, err)
	_, err = f.store.CreateRole(db.Role{Slug: "theirs", Name: "Theirs", ProjectID: &other.ID})
	require.NoError(t, err)
	w, _ := f.send(t, f.owner, http.MethodDelete, f.path("/roles/theirs?force=true"), "")
	assert.Equal(t, http.StatusNotFound, w.Code, "a role of another project is not there")
}

// A role decides what its members may do, so a manager, who cannot manage members, cannot write roles.
func TestProjectRoles_OnlyWhoManagesUsersWrites(t *testing.T) {
	f := newProjectRolesFixture(t)
	for _, actor := range []db.User{f.manager, f.teammate} {
		for _, request := range []struct{ method, path, body string }{
			{http.MethodPost, "/roles", `{"slug":"x","name":"x","permissions":15}`},
			{http.MethodPut, "/roles/team-app", `{"name":"x","permissions":15}`},
			{http.MethodDelete, "/roles/team-app?force=true", ""},
		} {
			w, _ := f.send(t, actor, request.method, f.path(request.path), request.body)
			assert.Equal(t, http.StatusForbidden, w.Code, "%s %s %s", actor.Username, request.method, request.path)
		}
	}
	stored, err := f.store.GetProjectRole(f.project.ID, "team-app")
	require.NoError(t, err)
	assert.Equal(t, db.ProjectUserPermission(0), stored.Permissions)
}

func TestProjectRoles_DeleteInUseNeedsForce(t *testing.T) {
	f := newProjectRolesFixture(t)

	w, _ := f.send(t, f.owner, http.MethodDelete, f.path("/roles/team-app"), "")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var conflict struct {
		Impact db.RoleImpact `json:"impact"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conflict))
	assert.Equal(t, 1, conflict.Impact.Members)
	assert.Equal(t, 1, conflict.Impact.TemplateGrants)

	w, rec := f.send(t, f.owner, http.MethodDelete, f.path("/roles/team-app?force=true"), "")
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	recorded := rec.All()
	require.Len(t, recorded, 2)
	assert.Equal(t, audit.IAMMembershipRemove, recorded[0].Event.Kind)
	assert.Equal(t, "teammate", recorded[0].Event.Target.Name)
	assert.Equal(t, audit.IAMProjectRoleDefinitionDelete, recorded[1].Event.Kind)
	_, err := f.store.GetProjectMember(f.project.ID, f.teammate.ID)
	assert.ErrorIs(t, err, db.ErrNotFound)
}

func TestProjectRoles_TeamSeesOnlyItsTemplate(t *testing.T) {
	f := newProjectRolesFixture(t)

	w, _ := f.send(t, f.teammate, http.MethodGet, f.path("/templates"), "")
	require.Equal(t, http.StatusOK, w.Code)
	var templates []db.Template
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &templates))
	require.Len(t, templates, 1)
	assert.Equal(t, f.app.ID, templates[0].ID)

	w, _ = f.send(t, f.teammate, http.MethodGet, f.path("/tasks"), "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `[]`, w.Body.String(), "the run of the hidden template is not listed")

	proxmox := strconv.Itoa(f.proxmox.ID)
	task := strconv.Itoa(f.proxmoxTask.ID)
	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, "/templates/" + proxmox, ""},
		{http.MethodPost, "/tasks", `{"template_id":` + proxmox + `}`},
		{http.MethodPost, "/tasks", `{"template_name":"proxmox"}`},
		{http.MethodGet, "/tasks/" + task, ""},
		{http.MethodGet, "/tasks/" + task + "/output", ""},
		{http.MethodGet, "/tasks/" + task + "/raw_output", ""},
		{http.MethodPost, "/tasks/" + task + "/stop", ""},
	} {
		w, _ := f.send(t, f.teammate, request.method, f.path(request.path), request.body)
		assert.Equal(t, http.StatusNotFound, w.Code, "%s %s %s", request.method, request.path, request.body)
	}

	for _, path := range []string{"/environment", "/keys", "/inventory", "/repositories", "/backup", "/schedules", "/users"} {
		w, _ := f.send(t, f.teammate, http.MethodGet, f.path(path), "")
		assert.Equal(t, http.StatusForbidden, w.Code, path)
	}

	w, _ = f.send(t, f.outside, http.MethodGet, f.path("/templates"), "")
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// The template grant lets a team start the template as it is: not another playbook, not other variables.
func TestProjectRoles_TeamCannotBendItsTemplate(t *testing.T) {
	f := newProjectRolesFixture(t)
	app := strconv.Itoa(f.app.ID)
	for name, body := range map[string]string{
		"another playbook": `{"template_id":` + app + `,"playbook":"proxmox.yml"}`,
		"another variable": `{"template_id":` + app + `,"environment":"{\"ansible_ssh_common_args\":\"x\"}"}`,
		"another secret":   `{"template_id":` + app + `,"secret":"{\"ansible_password\":\"x\"}"}`,
		"not an object":    `{"template_id":` + app + `,"environment":"[1]"}`,
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := f.send(t, f.teammate, http.MethodPost, f.path("/tasks"), body)
			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.True(t, strings.Contains(w.Body.String(), "role") || strings.Contains(w.Body.String(), "JSON"), w.Body.String())
		})
	}
	tasks, err := f.store.GetTemplateTasks(f.project.ID, f.app.ID, db.RetrieveQueryParams{})
	require.NoError(t, err)
	assert.Empty(t, tasks, "a refused task is not stored")
}
