// The evals drive RAK's orchestrator directly, and Go lets only code under
// github.com/og-inframan/rak/api import its internal packages: so the
// module's path is under the api's, though its folder is beside it (README.md).
module github.com/og-inframan/rak/api/evals

go 1.26.0

require (
	github.com/inframan-tech/inframan-go v0.0.0-20261125075725-565786ae8148
	github.com/og-inframan/rak/api v0.0.0-00010101000000-000000000000
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/pgx/v5 v5.9.2 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

// The api is built beside the evals.
replace github.com/og-inframan/rak/api => ../api
