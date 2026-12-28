# Project roles (teams)

Cases run in order and share the fixture. `P` is the project ID, `A` and `X` the IDs of the
templates **App** and **Proxmox**.

⚠️ Cases 1 and 2 were clicked through on the community build, case 3 was run through the API on an
earlier build of this change. Case 4 is covered by a Go test only.

## Fixture

UI in English, community build, local runner.

1. As an admin create project **Infra**. Add a local Git repository holding `app.sh`
   (`echo APP-RAN`) and `proxmox.sh` (`echo PROXMOX-RAN`), a key of type **None**, a static
   inventory `localhost`, and a variable group **proxmox-root** `{"proxmox_password":"fake"}`.
2. Create Bash templates **App** (`app.sh`) and **Proxmox** (`proxmox.sh`, group **proxmox-root**).
3. Create the user `bob`.

A wait is for a task status `success` or `error`, 60 seconds at most.

## 1. An owner creates a team

1. **Team → Roles → New role**: name `Equipe App`, no permission. The role is listed with scope
   **Project**.
2. **App → Permissions → Add Role**: **Equipe App**, **Can run this template**. The grant is listed.
3. **Team → Members**: add `bob` with the role **Equipe App** only.

## 2. A member sees and runs only the granted template

1. Sign in as `bob`, open **Task Templates**. Only **App** is listed.
2. Run **App**. Status `success`, the log has `APP-RAN` and no `PROXMOX-RAN`.

## 3. Everything else is refused through the API

As `bob`:

| Request | Result |
| --- | --- |
| `GET /api/project/P/templates/X` | 404 |
| `POST /api/project/P/tasks` `{"template_id":X}` | 404 |
| `POST /api/project/P/tasks` `{"template_name":"Proxmox"}` | 404 |
| `POST /api/project/P/tasks` `{"template_id":A,"playbook":"proxmox.sh"}` | 400 `your role cannot change the playbook of this template` |
| `POST /api/project/P/tasks` `{"template_id":A,"environment":"{\"x\":\"1\"}"}` | 400 `your role can set only the survey variables of this template` |
| `GET /api/project/P/environment`, `/keys`, `/inventory`, `/backup` | 403 |
| `POST /api/project/P/roles` `{"slug":"z","name":"z","permissions":15}` | 403 |
| `PUT /api/project/P/templates/A` | 403 |

No task is created by the refused requests.

## 4. A manager cannot write roles

1. Add a user with the role **Manager**, sign in. `POST /api/project/P/roles` answers 403, the
   list of roles is unchanged.
