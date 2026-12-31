package resourceenv

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"
)

// Environment holds the Project's effective settings without consulting the process.
type Environment map[string]string

// ReadProjectEnvironment expands each file independently. Merging the raw
// text first would let an owner assignment interpolate a fallback-only value.
func ReadProjectEnvironment(root string) (Environment, error) {
	values := Environment{}
	for _, name := range []string{".env.example", ".env"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		loaded, err := godotenv.UnmarshalBytes(data)
		if err != nil {
			// The parser error can include the rest of the file, including secrets.
			return nil, fmt.Errorf("read %s: invalid dotenv syntax", name)
		}
		maps.Copy(values, loaded)
	}
	return values, nil
}
