package docs

import (
	"context"
	"testing"
)

func TestCachingProviderLoadsDocumentsOnce(t *testing.T) {
	source := &countingProvider{
		manifest: Manifest{Version: "test", Revision: "rev1"},
		documents: []Document{
			{Path: "index.md", Title: "Home", Content: "# Home\n"},
		},
	}
	provider := &CachingProvider{Provider: source}

	if got := provider.KnownRevision(); got != "" || source.documentCalls != 0 {
		t.Fatal("cold revision loaded docs")
	}
	for i := 0; i < 3; i++ {
		documents, err := provider.Documents(context.Background())
		if err != nil {
			t.Fatalf("documents: %v", err)
		}
		if len(documents) != 1 {
			t.Fatalf("expected one document, got %d", len(documents))
		}
	}
	if got := provider.KnownRevision(); got != "rev1" {
		t.Fatalf("loaded revision = %q", got)
	}
	if source.documentCalls != 1 {
		t.Fatalf("expected one source document load, got %d", source.documentCalls)
	}
}

type countingProvider struct {
	manifest      Manifest
	documents     []Document
	manifestCalls int
	documentCalls int
}

// Manifest counts metadata reads so the test can detect redundant loads.
func (p *countingProvider) Manifest(context.Context) (Manifest, error) {
	p.manifestCalls++
	return p.manifest, nil
}

// Documents counts reads of the fixture's Markdown documents.
func (p *countingProvider) Documents(context.Context) ([]Document, error) {
	p.documentCalls++
	return p.documents, nil
}
