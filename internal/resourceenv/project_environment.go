package resourceenv

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"
)

// DotenvLayers captures each Project file once so topology and driver discovery
// see the same inputs. The layers stay separate for per-file variable expansion.
type DotenvLayers struct {
	layers []dotenvLayer
}

// dotenvLayer retains the source name for errors without including its contents.
type dotenvLayer struct {
	name string
	data []byte
}

// ReadDotenvLayers snapshots the fallback before the owning Project settings.
func ReadDotenvLayers(root string) (DotenvLayers, error) {
	var snapshot DotenvLayers
	for _, name := range []string{".env.example", ".env"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return DotenvLayers{}, fmt.Errorf("read %s: %w", name, err)
		}
		snapshot.layers = append(snapshot.layers, dotenvLayer{name: name, data: data})
	}
	return snapshot, nil
}

// Source separates adjacent assignments even if a file lacks a trailing newline.
func (s DotenvLayers) Source() []byte {
	var source []byte
	for _, layer := range s.layers {
		source = append(source, layer.data...)
		if len(layer.data) == 0 || layer.data[len(layer.data)-1] != '\n' {
			source = append(source, '\n')
		}
	}
	return source
}

// Values expands each file independently before owner settings replace defaults.
func (s DotenvLayers) Values() (map[string]string, error) {
	values := map[string]string{}
	for _, layer := range s.layers {
		loaded, err := godotenv.UnmarshalBytes(layer.data)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", layer.name, err)
		}
		maps.Copy(values, loaded)
	}
	return values, nil
}

// ReadProjectEnvironment reads the Project's dotenv layers without changing process state.
func ReadProjectEnvironment(root string) (map[string]string, error) {
	snapshot, err := ReadDotenvLayers(root)
	if err != nil {
		return nil, err
	}
	return snapshot.Values()
}
