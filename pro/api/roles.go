package api

import (
	"net/http"
	"slices"

	"github.com/semaphoreui/semaphore/api/helpers"
	"github.com/semaphoreui/semaphore/db"
	"github.com/semaphoreui/semaphore/services/audit"
)

// RolesController manages the roles of a project. Roles shared between projects are not managed here.
type RolesController struct {
	roleRepo db.RoleRepository
}

func NewRolesController(roleRepo db.RoleRepository) *RolesController {
	return &RolesController{
		roleRepo: roleRepo,
	}
}

func (c *RolesController) GetGlobalRole(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}

func (c *RolesController) GetRoles(w http.ResponseWriter, r *http.Request) {
	helpers.WriteJSON(w, http.StatusOK, []string{})
}

func (c *RolesController) AddRole(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}

func (c *RolesController) UpdateRole(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}

func (c *RolesController) DeleteRole(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}

// Project-specific role methods
func (c *RolesController) GetProjectRoles(w http.ResponseWriter, r *http.Request) {
	project := helpers.GetFromContext(r, "project").(db.Project)

	roles, err := c.roleRepo.GetProjectRoles(project.ID)
	if err != nil {
		helpers.WriteError(w, err)
		return
	}

	helpers.WriteJSON(w, http.StatusOK, append([]db.Role{}, roles...))
}

// GetProjectAndSharedRoles lists the roles a member of the project can be given.
func (c *RolesController) GetProjectAndSharedRoles(w http.ResponseWriter, r *http.Request) {
	project := helpers.GetFromContext(r, "project").(db.Project)

	shared, err := c.roleRepo.GetSharedRoles()
	if err != nil {
		helpers.WriteError(w, err)
		return
	}
	own, err := c.roleRepo.GetProjectRoles(project.ID)
	if err != nil {
		helpers.WriteError(w, err)
		return
	}

	roles := make([]db.Role, 0, len(shared)+len(own))
	for _, role := range shared {
		if role.Builtin {
			roles = append(roles, role)
		}
	}
	helpers.WriteJSON(w, http.StatusOK, append(roles, own...))
}

func (c *RolesController) AddProjectRole(w http.ResponseWriter, r *http.Request) {
	project := helpers.GetFromContext(r, "project").(db.Project)

	var body db.Role
	if !helpers.Bind(w, r, &body) {
		return
	}

	// The project comes from the URL, so a role cannot be planted in another project or shared between all.
	role := db.Role{Slug: body.Slug, Name: body.Name, Permissions: body.Permissions, ProjectID: &project.ID}
	if err := db.ValidateRole(role, true); err != nil {
		helpers.WriteError(w, err)
		return
	}

	role, err := c.roleRepo.CreateRole(role)
	if err != nil {
		helpers.WriteError(w, err)
		return
	}

	recordRole(r, audit.IAMProjectRoleDefinitionCreate, project.ID, role,
		audit.RoleMetadata{Slug: role.Slug, Permissions: audit.PermissionNames(role.Permissions)})

	helpers.WriteJSON(w, http.StatusCreated, role)
}

func (c *RolesController) GetProjectRole(w http.ResponseWriter, r *http.Request) {
	role, ok := c.loadProjectRole(w, r)
	if !ok {
		return
	}
	helpers.WriteJSON(w, http.StatusOK, role)
}

// UpdateProjectRole changes the name and the permissions, the slug stays.
func (c *RolesController) UpdateProjectRole(w http.ResponseWriter, r *http.Request) {
	role, ok := c.loadProjectRole(w, r)
	if !ok {
		return
	}

	var body db.Role
	if !helpers.Bind(w, r, &body) {
		return
	}
	role.Name = body.Name
	role.Permissions = body.Permissions

	if err := db.ValidateRole(role, false); err != nil {
		helpers.WriteError(w, err)
		return
	}
	if err := c.roleRepo.UpdateRole(role); err != nil {
		helpers.WriteError(w, err)
		return
	}

	recordRole(r, audit.IAMProjectRoleDefinitionUpdate, *role.ProjectID, role,
		audit.RoleMetadata{Slug: role.Slug, Permissions: audit.PermissionNames(role.Permissions)})

	w.WriteHeader(http.StatusNoContent)
}

// DeleteProjectRole refuses a role that is in use with 409 and the impact, unless force is set.
func (c *RolesController) DeleteProjectRole(w http.ResponseWriter, r *http.Request) {
	role, ok := c.loadProjectRole(w, r)
	if !ok {
		return
	}
	metadata := audit.RoleDeleteMetadata{Slug: role.Slug}

	if r.URL.Query().Get("force") != "true" {
		assigned, err := c.roleRepo.GetRoleAssignments(role.ID)
		if err != nil {
			helpers.WriteError(w, err)
			return
		}
		if impact := assigned.Impact(); impact != (db.RoleImpact{}) {
			helpers.WriteJSON(w, http.StatusConflict, map[string]any{
				"error":  "the role is assigned",
				"impact": impact,
			})
			return
		}
		// The foreign keys refuse a role that got an assignment since the check.
		if err = c.roleRepo.DeleteRole(role.ID); err != nil {
			helpers.WriteError(w, err)
			return
		}
	} else {
		assigned, err := c.roleRepo.DeleteRoleWithAssignments(role.ID, false)
		if err != nil {
			helpers.WriteError(w, err)
			return
		}
		impact := assigned.Impact()
		metadata.Impact = &impact
		recordRemovedMembers(r, role, assigned.Members)
	}

	recordRole(r, audit.IAMProjectRoleDefinitionDelete, *role.ProjectID, role, metadata)

	w.WriteHeader(http.StatusNoContent)
}

// loadProjectRole finds the role of the URL among the roles of the project only. The answer is written on failure.
func (c *RolesController) loadProjectRole(w http.ResponseWriter, r *http.Request) (db.Role, bool) {
	project := helpers.GetFromContext(r, "project").(db.Project)
	slug, ok := helpers.GetStrParamOrAbort("role_slug", w, r)
	if !ok {
		return db.Role{}, false
	}
	role, err := c.roleRepo.GetProjectRole(project.ID, slug)
	if err != nil {
		helpers.WriteError(w, err)
		return db.Role{}, false
	}
	return role, true
}

func recordRole(r *http.Request, kind audit.Kind, projectID int, role db.Role, metadata any) {
	helpers.Audit(r).Record(r.Context(), audit.Event{
		Kind:      kind,
		Target:    audit.ResourceTarget(audit.TargetProjectRoleDefinition, role.ID, role.Name),
		ProjectID: projectID,
		Metadata:  metadata,
	})
}

// recordRemovedMembers records what each member lost with the deleted role.
func recordRemovedMembers(r *http.Request, deleted db.Role, members []db.RoleMember) {
	for _, member := range members {
		left := slices.DeleteFunc(slices.Clone(member.Roles), func(role db.Role) bool { return role.ID == deleted.ID })
		event := audit.Event{
			Kind:      audit.IAMProjectRoleChange,
			Target:    audit.UserTarget(member.UserID, member.Username),
			ProjectID: member.ProjectID,
			Metadata: audit.ProjectRoleMetadata{
				OldRoles:    audit.NewRoleRefs(member.Roles),
				NewRoles:    audit.NewRoleRefs(left),
				DeletedRole: audit.NewRoleRef(deleted),
			},
		}
		if len(left) == 0 && !member.Mapped {
			event.Kind = audit.IAMMembershipRemove
			event.Metadata = audit.MembershipMetadata{
				Roles:       audit.NewRoleRefs(member.Roles),
				DeletedRole: audit.NewRoleRef(deleted),
			}
		}
		helpers.Audit(r).Record(r.Context(), event)
	}
}
