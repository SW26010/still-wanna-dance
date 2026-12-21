package buildinfo

import (
	_ "embed"
	"encoding/json"
)

//go:embed repository.json
var repositoryJSON []byte

// Repository is set by the release build. Direct builds use the checked-in
// name for the About link before the first successful update check.
var Repository string
var RepositoryID string

func init() {
	var project struct {
		ID    string
		Names []string
	}
	if err := json.Unmarshal(repositoryJSON, &project); err != nil {
		panic(err)
	}
	RepositoryID = project.ID
	if Repository == "" {
		Repository = project.Names[0]
	}
}
