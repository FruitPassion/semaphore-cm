package projects

import (
	"net/http/httptest"
	"testing"

	"github.com/semaphoreui/semaphore/api/helpers"
	"github.com/semaphoreui/semaphore/db"
	"github.com/stretchr/testify/assert"
)

func TestCheckGrantedTask_AcceptsWhatTheTemplateOffers(t *testing.T) {
	tpl := db.Template{SurveyVars: []db.SurveyVar{{Name: "version"}, {Name: "token"}}}
	for name, task := range map[string]db.Task{
		"nothing":          {},
		"empty objects":    {Environment: "{}", Secret: "{}"},
		"survey variables": {Environment: `{"version":"1"}`, Secret: `{"token":"x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, checkGrantedTask(task, tpl))
		})
	}
}

// Only a member who runs through a template grant is held to the template: the built-in roles keep what
// they could do.
func TestRunsOnGrantOnly(t *testing.T) {
	tests := []struct {
		name        string
		admin       bool
		permissions db.ProjectUserPermission
		want        bool
	}{
		{"team role", false, 0, true},
		{"read only role", false, db.CanReadProject, true},
		{"task runner", false, db.CanRunProjectTasks | db.CanReadProject, false},
		{"manager", false, db.CanManageProjectResources | db.CanReadProject, false},
		{"admin", true, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			member := db.ProjectMember{Roles: []db.Role{{Permissions: tt.permissions}}}
			r := helpers.SetContextValue(httptest.NewRequest("POST", "/", nil), "projectMember", member)
			assert.Equal(t, tt.want, runsOnGrantOnly(r, &db.User{Admin: tt.admin}))
		})
	}
}
