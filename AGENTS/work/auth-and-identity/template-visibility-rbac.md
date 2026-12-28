# Template visibility and project roles (teams)

Several teams share one project, each sees and runs only the templates granted to its role.
Implemented; a team is a project role **with no project permission** plus grants on templates.

## How it works

- Read filtering: `CanReadProject` (128) on a role shows the whole project, on a grant only that
  object. SQL filters in `db/sql/visibility.go`; a hidden template or task answers 404.
- Role CRUD of a project: `pro/api/roles.go`, turned on by `custom_roles_management` in
  `pro/pkg/features`. Shared roles, global roles and group mappings are still stubs.
- Writing roles needs `CanManageProjectUsers` (owner, admin): with resource management alone a
  manager could raise their own role.
- A member whose run right comes only from a template grant (`runsOnGrantOnly`,
  `api/projects/tasks.go`) cannot override the playbook and may set only survey variables.

## ⚠️ What the code does not stop (2026-12-28)

- A grant to **edit** a template: the team could attach any variable group and print it.
- "Allow override inventory" on a team template: any inventory of the project, with its SSH keys.
- Task params of Terraform templates (`destroy`, `auto_approve`) are not gated by the template.
- Grants add up: built-in Task Runner and Manager run every template, Guest reads all of them.
- A task runner (project-wide run) can still override the playbook and set any extra variable.

For secrets such as Proxmox root variables, a separate project with admins only is the strongest
isolation.
