package eval

import (
	"fmt"
	"path"
)

// embeddedOpenAPI pairs a candidate's embedded document with the index produced by a verified App build.
type embeddedOpenAPI struct {
	change ProjectChange
	index  string
}

// changedOpenAPIEmbeds limits derived-file ownership to regular documents for Apps the verifier rebuilds.
func changedOpenAPIEmbeds(commands []commandContract, changes []ProjectChange) []embeddedOpenAPI {
	var documents []embeddedOpenAPI
	for _, command := range commands {
		for _, build := range command.standardBuilds {
			var app, index string
			switch {
			case len(build) == 2 && build[0] == "forj" && build[1] == "build":
				app, index = "app", "build/openapi.json"
			case len(build) == 3 && build[0] == "forj" && build[2] == "build":
				app, index = build[1], path.Join("build", build[1], "openapi.json")
			default:
				continue
			}
			for _, change := range changes {
				if change.Path == path.Join("cmd", app, "openapi.json") && generatedDocumentChange(change) {
					documents = append(documents, embeddedOpenAPI{change: change, index: index})
				}
			}
		}
	}
	return documents
}

// generatedDocumentChange accepts generated data while preserving the type and permissions of an existing document.
func generatedDocumentChange(change ProjectChange) bool {
	if change.After.Kind != "file" || change.After.Mode&0o111 != 0 {
		return false
	}
	return change.Before.Kind == "" || (change.Before.Kind == "file" && change.Before.Mode == change.After.Mode)
}

// verifyOpenAPIEmbeds compares sealed candidate bytes with the index emitted during isolated regeneration.
func verifyOpenAPIEmbeds(reader readableCommandSession, documents []embeddedOpenAPI) EndpointResult {
	result := EndpointResult{ID: "openapi-output-parity", Status: EndpointPassed}
	for _, doc := range documents {
		body, err := reader.ReadFile(doc.index)
		if err != nil {
			result.Status = EndpointFailed
			result.Details = fmt.Sprintf("read regenerated %s: %v", doc.index, err)
			return result
		}
		if doc.change.After.Digest != digestBytes(body) {
			result.Status = EndpointFailed
			result.Details = doc.change.Path + " differs from the regenerated OpenAPI document"
			return result
		}
	}
	return result
}
