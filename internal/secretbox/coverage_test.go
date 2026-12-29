package secretbox

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	secretColumn = regexp.MustCompile(`\b(pat_token|access_token|refresh_token|client_secret|webhook_secret)\b`)
	sqlVerb      = regexp.MustCompile(`(?i)\b(select|insert\s+into|update\s+\w+|set)\b`)
)

// Functions that name a secret column in SQL without calling secretbox themselves.
// Every entry needs a reason; a new one means a read or write path was added.
var exempt = map[string]string{
	"cmd/mrmodel/lib/db.go:FetchIntegrationTokens":                   "raw dump tool; its one consumer decrypts",
	"storage/providers/github/token_store.go:SetAppConnectorFlags":   "only writes an empty token",
	"storage/providers/github/token_store.go:DisconnectAppConnector": "only writes an empty token",
}

// Query text kept in a package-level variable, read through a helper that decrypts.
var exemptDecls = map[string]string{
	"storage/providers/github/token_store.go:appConnectorColumns": "scanned by scanRecord, which decrypts",
}

// Every function whose SQL touches an encrypted column must encrypt or decrypt.
// The check is per function: one decrypting function does not cover its neighbours.
func TestEverySecretColumnQueryUsesSecretbox(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := 0
	for _, dir := range []string{"internal", "storage", "cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if dir == "pkg" {
					return filepath.SkipDir
				}
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "internal/secretbox/") {
				return nil // the package itself
			}
			for _, decl := range file.Decls {
				queries, calls := false, false
				ast.Inspect(decl, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.BasicLit:
						if v.Kind != token.STRING {
							return true
						}
						s, _ := strconv.Unquote(v.Value)
						// A bare column list counts too: it is spliced into a query.
						if secretColumn.MatchString(s) && (sqlVerb.MatchString(s) || strings.Contains(s, "COALESCE(")) {
							queries = true
						}
					case *ast.SelectorExpr:
						if id, ok := v.X.(*ast.Ident); ok && id.Name == "secretbox" {
							calls = true
						}
					case *ast.CallExpr:
						// Helpers that decrypt on behalf of the function calling them.
						if id, ok := v.Fun.(*ast.Ident); ok && (id.Name == "tokenSuffix" || id.Name == "scanAzureDevOpsToken") {
							calls = true
						}
					}
					return true
				})
				if !queries {
					continue
				}
				seen++
				name := declName(decl)
				key := rel + ":" + name
				if exempt[key] == "" && exemptDecls[key] == "" && !calls {
					t.Errorf("%s queries an encrypted column without using secretbox", key)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 30 {
		t.Fatalf("only %d queries found; the scan is no longer looking in the right place", seen)
	}
}

func declName(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return d.Name.Name
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if v, ok := spec.(*ast.ValueSpec); ok {
				return v.Names[0].Name
			}
		}
	}
	return "?"
}
