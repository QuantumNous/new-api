// Run from the repository root with a local checkout of new-api-plugins:
// PLUGIN_REPOSITORY=$(cd ../new-api-plugins && pwd) go test -count=1 ./.github/release
package release

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type indexedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type version struct {
	indexedFile
	Version   string      `json:"version"`
	Changelog indexedFile `json:"changelog"`
}

type entry struct {
	Key      string      `json:"key"`
	Latest   string      `json:"latest"`
	Versions []version   `json:"versions"`
	Icon     indexedFile `json:"iconFile"`
}

func checkIndexedFile(t *testing.T, repo *os.Root, file indexedFile, wantPath string) []byte {
	t.Helper()
	require.Equal(t, wantPath, file.Path, "index.json path")
	data, err := repo.ReadFile(wantPath)
	require.NoError(t, err)
	require.NotEmpty(t, data, "%s is empty", wantPath)
	assert.Equal(t, fmt.Sprintf("%x", sha256.Sum256(data)), file.SHA256, "%s has a stale index.json digest", wantPath)
	return data
}

func TestPluginSync(t *testing.T) {
	dir := os.Getenv("PLUGIN_REPOSITORY")
	require.NotEmpty(t, dir, "set PLUGIN_REPOSITORY to the new-api-plugins checkout")
	repo, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer repo.Close()

	data, err := repo.ReadFile("index.json")
	require.NoError(t, err)
	var index struct {
		IndexVersion int     `json:"indexVersion"`
		Plugins      []entry `json:"plugins"`
	}
	require.NoError(t, common.Unmarshal(data, &index))
	require.Equal(t, 1, index.IndexVersion)
	byKey := make(map[string]entry, len(index.Plugins))
	for _, p := range index.Plugins {
		_, exists := byKey[p.Key]
		require.False(t, exists, "duplicate index key %q", p.Key)
		byKey[p.Key] = p
	}

	// The host compiled and registered the embedded modules at startup. Treat
	// the marketplace as data only. It also contains plugins we don't bundle.
	builtins := jsplugin.DefaultRegistry.Generation().Plugins()
	require.NotEmpty(t, builtins)
	for _, plugin := range builtins {
		key, want := plugin.Meta.Key, plugin.Meta.Version
		t.Run(key+"@"+want, func(t *testing.T) {
			p, ok := byKey[key]
			require.True(t, ok, "missing plugin %s in index.json", key)
			require.Equal(t, want, p.Latest, "marketplace latest must match the built-in version")
			var matches []version
			for _, v := range p.Versions {
				if v.Version == want {
					matches = append(matches, v)
				}
			}
			require.Len(t, matches, 1, "expected exactly one index entry for %s@%s", key, want)
			v := matches[0]
			base := path.Join("plugins/tasks", key)
			published := checkIndexedFile(t, repo, v.indexedFile, path.Join(base, want, "plugin.js"))
			source, err := plugins.Source(key)
			require.NoError(t, err)
			assert.True(t, source == string(published), "%s differs from the built-in source. Publish changes under a new version.", v.Path)
			checkIndexedFile(t, repo, v.Changelog, path.Join(base, want, "CHANGELOG.md"))

			if mediaType, icon, ok := plugins.Icon(key); ok {
				name := "icon.svg"
				if mediaType == "image/png" {
					name = "icon.png"
				}
				logo := checkIndexedFile(t, repo, p.Icon, path.Join(base, name))
				assert.Equal(t, sha256.Sum256(icon), sha256.Sum256(logo), "%s differs from the built-in icon", p.Icon.Path)
			}
		})
	}

	for _, name := range []string{"v1.md", "v1.d.ts", "v1.schema.json"} {
		t.Run(name, func(t *testing.T) {
			source, err := os.ReadFile(filepath.Join("..", "..", "pluginkit", name))
			require.NoError(t, err)
			published, err := repo.ReadFile(path.Join("docs/plugin-api", name))
			require.NoError(t, err)
			assert.Equal(t, sha256.Sum256(source), sha256.Sum256(published), "sync pluginkit/%s to docs/plugin-api/%s", name, name)
		})
	}
}
