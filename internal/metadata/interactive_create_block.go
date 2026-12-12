package metadata

// InteractiveCreateBlock uses a trusted, database-wide boolean setting to
// disable interactive creation. A missing setting leaves current behavior in place.
type InteractiveCreateBlock struct {
	Setting     string `yaml:"setting"`
	Message     string `yaml:"message"`
	IncludeREST bool   `yaml:"include_rest"`
}
