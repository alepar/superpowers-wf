package superauto

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto/legacy"
)

//go:generate go run ./schemagen

// AgentSchemaDirectory is the schema export's path within the skills tree.
const AgentSchemaDirectory = "super-code/scripts/agent-schemas"

const agentSchemaIndex = "index.json"

func registerAgentStringEnum[T ~string](d *wf.Def, name string, values ...string) {
	options := make([]T, len(values))
	for i, value := range values {
		options[i] = T(value)
	}
	wf.NewEnum(d, name, options...)
}

// AgentSchemaFiles renders the registered workflow and legacy agent schemas.
// Keys are slash-separated paths relative to AgentSchemaDirectory.
// The index maps full state paths to schema filenames. States that expose
// identical schemas share a file, including across registered workflows.
func AgentSchemaFiles() map[string][]byte {
	files := make(map[string][]byte)
	index := make(map[string]string)
	for _, registration := range Registrations() {
		for _, agent := range wf.AgentOutputSchemas(registration.Def) {
			name := fmt.Sprintf("%x.json", sha256.Sum256(agent.Schema))
			index[agent.Path] = name
			files[name] = append(agent.Schema, '\n')
		}
	}
	for name, schema := range legacy.Schemas() {
		files["legacy/"+name+".json"] = append(schema, '\n')
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		panic(err) // the index is a map of strings
	}
	files[agentSchemaIndex] = append(data, '\n')
	return files
}
