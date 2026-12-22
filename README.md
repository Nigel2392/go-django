# go-django (v2)

![1719351174099](.github/image/README/1719351174099.png)

[![Build Framework](https://img.shields.io/github/actions/workflow/status/Nigel2392/go-django/test_go.yml?branch=main)](https://github.com/Nigel2392/go-django/actions)
[![Build ORM](https://img.shields.io/github/actions/workflow/status/Nigel2392/go-django/queries_test_go.yml?branch=main)](https://github.com/Nigel2392/go-django/actions)
[![License](https://img.shields.io/github/license/Nigel2392/go-django)](https://github.com/Nigel2392/go-django/blob/main/LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/Nigel2392/go-django.svg)](https://pkg.go.dev/github.com/Nigel2392/go-django)

**Django** rewritten to **Golang**.

No affiliation with the official Django project.

This is a non-AI rewrite of the Django framework in Golang. AI is only used to help with documentation, tests and finding causes of failures. Errors are fixed by hand.

The goal is to provide a similar experience to Django, but with the performance of Golang.

At the core this is meant to be a web framework, but it also includes sub-packages to create a CMS-like experience.

Any database logic can be implemented with the [`queries`](./queries/docs/README.md) subpackage, providing an experience similar to
the Django ORM — with zero-codegen static schemas (`fattrs.Schema`) that stay within ~1.3–1.9× of hand-written raw `database/sql` even on 3-level many-to-many graphs (see [ORM Benchmarks](#orm-performance)).

You can run an example blog- application by cloning the repository and executing:

```bash
mkdir ./.private/blogapp
go run ./examples/blogapp makemigrations
go run ./examples/blogapp migrate
go run ./examples/blogapp createuser -s # -s to make superuser, -i to make inactive user
go run ./examples/blogapp

# Navigate to: http://127.0.0.1:8080/admin/login
# Explore!
```

Latest version: `v1.7.1.1`

## Installation

The package is easily installed with `go get`.

```bash
go get github.com/Nigel2392/go-django@v1.7.1.1
go get github.com/Nigel2392/go-django/queries@v1.7.1.1
```

The [CLI](./docs/cli.md) can optionally be installed with `go install`.

This will provide some useful utilities to help you get started, like creating a new project, app or Dockerfile.

```bash
go install github.com/Nigel2392/go-django/cmd/go-django@v1.7.1.1
```

Or to install the SQLC plugin to auto- generate SQL queries and [go-django definitions](./docs/sqlc.md) from your SQL database.

```bash
go install github.com/Nigel2392/go-django/cmd/go-django-definitions@v1.7.1.1
```

## Docs

- [Using the CLI](./docs/cli.md)
- [Configuring your server](./docs/configuring.md)
- [Creating an app](./docs/apps.md)
- [Setting up Routing](./docs/routing.md)
- [Working with context](./docs/context.md)
- [Working with the Filesystem](./docs/filesystem.md)
- [Rendering Your Templates](./docs/rendering.md)
- [Easily rendering Views](./docs/views.md)
- [Creating Forms](./docs/forms/readme.md)
  - [Working with Fields](./docs/forms/fields.md)
  - [Working with Widgets](./docs/forms/widgets.md)
  - [Passing and creating Media](./docs/forms/media.md)
  - [Model Forms](./docs/forms/modelforms.md)
  - [Formsets](./docs/forms/formsets.md)
- [Information about models](./docs/models.md)
  - [Defining your models](./docs/attrs/attrs.md)
  - [Auto-generating GO-django models](./docs/sqlc.md)
  - [Usage of Contenttypes](./docs/contenttypes.md)
- [Handling Errors](./docs/errors.md)
- [System Checks](./docs/checks.md)
- [Secrets, Signing and Encryption](./docs/secrets.md)
- [Translations (Core)](./docs/translations.md)
- [Deconstructing Objects](./docs/deconstruct.md)
- [Paginating your data](./docs/pagination.md)
- [Cache Management](./docs/cache.md)
- [Caching your Views](./docs/caching_views.md)
- [Sending Emails](./docs/mail.md)
- [Setting up Logging](./docs/logging.md)
- [Setting up and calling Hooks](./docs/hooks.md)
- [Serving your Staticfiles](./docs/staticfiles.md)
- [Working with permissions](./docs/permissions.md)
- [Creating Management Commands](./docs/commands.md)
- [Testing with Djester](./docs/testing.md)

### Contrib apps

- [sessions](./docs/apps/sessions.md)
- [admin](./docs/apps/admin/app.md)
- [auditlogs](./docs/apps/auditlogs.md)
- [auth](./docs/apps/auth/app.md)
- [blocks](./docs/apps/blocks.md)
- [chooser](./docs/apps/chooser.md)
- [documents](./docs/apps/documents.md)
- [filters](./docs/apps/filters.md)
- [images](./docs/apps/images.md)
- [oauth2](./docs/apps/oauth2.md)
- [messages](./docs/apps/messages.md)
- [pages](./docs/apps/pages/readme.md)
- [revisions](./docs/apps/revisions.md)
- [search](./docs/apps/search.md)
- [settings](./docs/apps/settings.md)
- [translations](./docs/apps/translations.md)
- [editorjs](./docs/apps/editor/editor.md)

## ORM Performance

No codegen required. Using `fattrs.Schema` (static struct-field offsets + precompiled scan plans), `go-django/queries` runs close to hand-written `database/sql` (AMD Ryzen 9 8940HX, in-memory SQLite, [queries/test/benchmarks](./queries/test/benchmarks)):

| Benchmark | Raw `database/sql` | `go-django` (`fattrs.Schema`) | Overhead |
|---|---|---|---|
| Simple select (500 rows) | `0.32 ms` / `59 KB` / `3,266 allocs` | `0.56 ms` / `180 KB` / `3,356 allocs` | **1.77× time**, **+90 allocs** |
| 1-level join + dedupe (500 + 500) | `0.98 ms` / `227 KB` / `8,186 allocs` | `2.06 ms` / `875 KB` / `11,439 allocs` | **2.10× time**, **1.40× allocs** |
| 3-level M2M join + through (10,000 rows) | `24.9 ms` / `3.57 MB` / `94,679 allocs` | `32.7 ms` / `4.38 MB` / `106,277 allocs` | **1.32× time**, **1.12× allocs** |
| 3-level M2M preload + through (3 queries) | `3.13 ms` / `771 KB` / `19,853 allocs` | `5.98 ms` / `2.23 MB` / `36,632 allocs` | **1.91× time**, **1.85× allocs** |

Reproduce with:

```bash
go test -tags="test sqlite testing_auth" -run="^$" -bench="." -benchmem ./queries/test/benchmarks
```

## Tested Databases

GO-Django is tested to work on the following databases:

- SQLite through [mattn/go-sqlite3](https://github.com/mattn/go-sqlite3)
- MySQL through [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql)
- Local MYSQL with [dolthub/go-mysql-server](https://github.com/dolthub/go-mysql-server) through [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql) (used internally for testing)
- MariaDB through [a custom driver](https://github.com/Nigel2392/go-django/queries/blob/main/src/drivers/drivers.go#L38) (with returning support, custom driver - use "mariadb" in `drivers.Open(...)`)
- Postgres through [jackc/pgx](https://github.com/jackc/pgx)

### Examples

- [Todo App](./docs/examples/todos.md)
- [Blog App](./docs/examples/blog.md)
- [Forms App](./docs/examples/formsapp.md)
- [Openauth2 App](./docs/examples/openauth2app.md)
- [Handling Server Errors](./docs/examples/server_errors.md)

### How to work with models in the database

- [go-django/queries](./queries/docs/README.md) - A library to help you create SQL queries specialized (and only useful) for go-django models.

## Projects written in Go-Django

- [Docker-Mailserver-Mailman](https://github.com/Nigel2392/docker-mailserver-mailman) - A backend interface for [Docker Mailserver](https://github.com/docker-mailserver/docker-mailserver) which manages Postfix and Dovecot accounts through LDAP.
