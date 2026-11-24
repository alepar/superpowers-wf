package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

func scopeConfigFormat(name string) string {
	switch extension := path.Ext(name); extension {
	case ".json", ".yaml", ".yml", ".toml":
		return extension
	default:
		return ""
	}
}

type scopeConfigAbsent struct{}

func scopeConfigBlob(format string, blobs map[string][]byte, id string) (any, bool) {
	if id != "" && strings.Trim(id, "0") == "" {
		return scopeConfigAbsent{}, true
	}
	data, ok := blobs[id]
	if !ok || len(data) > 1<<20 || !utf8.Valid(data) {
		return nil, false
	}
	switch format {
	case ".json":
		var value any
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			return nil, false
		}
		return value, true
	case ".yaml", ".yml":
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		var documents []any
		for {
			var value any
			switch err := decoder.Decode(&value); {
			case err == io.EOF:
				if len(documents) == 1 {
					return documents[0], true
				}
				return documents, true
			case err != nil, len(documents) == 64:
				return nil, false
			default:
				documents = append(documents, value)
			}
		}
	case ".toml":
		var value map[string]any
		err := toml.Unmarshal(data, &value)
		return value, err == nil
	default:
		return nil, false
	}
}

// Project file-level semantic changes. In minified config and multiline YAML
// or TOML values, raw diff lines can mix operative fields and private material.
func scopeConfigChanges(name, format string, blobs map[string][]byte, oldBlob, newBlob string) (string, bool) {
	old, oldOK := scopeConfigBlob(format, blobs, oldBlob)
	current, currentOK := scopeConfigBlob(format, blobs, newBlob)
	var out strings.Builder
	if !oldOK || !currentOK || !scopeConfigCompare(&out, path.Base(name) == "package.json", nil, old, current) {
		return "", false
	}
	return strings.TrimSuffix(out.String(), "\n"), true
}

var (
	scopeConfigField   = regexp.MustCompile(`^(?:@[A-Za-z0-9_.-]+/)?[A-Za-z_][A-Za-z0-9_.-]*$`)
	scopeConfigVersion = regexp.MustCompile(`^[~^]?[0-9]{1,4}(\.[0-9]{1,4}){1,2}$`)
	scopeConfigKeyTrim = strings.NewReplacer("-", "", "_", "", ".", "")
)

func scopeConfigPrivateField(key string) bool {
	key = scopeConfigKeyTrim.Replace(strings.ToLower(key))
	switch key {
	case "author", "comment", "comments", "description", "note", "notes", "rationale":
		return true
	}
	for _, secret := range []string{"apikey", "authorization", "credential", "password", "passphrase", "privatekey", "secret", "token"} {
		if strings.Contains(key, secret) {
			return true
		}
	}
	return false
}

func scopeConfigCompare(out *strings.Builder, manifest bool, fields []string, old, current any) bool {
	if len(fields) > 32 {
		return false
	}
	if reflect.DeepEqual(old, current) {
		return true
	}
	_, added := old.(scopeConfigAbsent)
	_, removed := current.(scopeConfigAbsent)
	oldMap, wasMap := old.(map[string]any)
	newMap, isMap := current.(map[string]any)
	if (wasMap || added) && (isMap || removed) && (len(oldMap) != 0 || len(newMap) != 0) {
		keys := make(map[string]bool, len(oldMap)+len(newMap))
		for key := range oldMap {
			keys[key] = true
		}
		for key := range newMap {
			keys[key] = true
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if scopeConfigPrivateField(key) {
				continue
			}
			before, after := scopeConfigValueAt(oldMap, key), scopeConfigValueAt(newMap, key)
			if reflect.DeepEqual(before, after) {
				continue
			}
			if len(key) > 64 || !scopeConfigField.MatchString(key) ||
				!scopeConfigCompare(out, manifest, append(fields, key), before, after) {
				return false
			}
		}
		return true
	}
	oldList, wasList := old.([]any)
	newList, isList := current.([]any)
	if (wasList || added) && (isList || removed) && (len(oldList) != 0 || len(newList) != 0) {
		for i := range max(len(oldList), len(newList)) {
			var before, after any = scopeConfigAbsent{}, scopeConfigAbsent{}
			if i < len(oldList) {
				before = oldList[i]
			}
			if i < len(newList) {
				after = newList[i]
			}
			if !scopeConfigCompare(out, manifest, append(fields, fmt.Sprintf("[%d]", i)), before, after) {
				return false
			}
		}
		return true
	}
	where := strings.Join(fields, ".")
	if where == "" {
		where = "document"
	}
	before, beforeOK := scopeConfigDisplay(manifest, fields, old)
	after, afterOK := scopeConfigDisplay(manifest, fields, current)
	if !beforeOK || !afterOK {
		return false
	}
	if before == after {
		fmt.Fprintf(out, "~%s = %s (changed)\n", where, after)
	} else {
		if !added {
			fmt.Fprintf(out, "-%s = %s\n", where, before)
		}
		if !removed {
			fmt.Fprintf(out, "+%s = %s\n", where, after)
		}
	}
	return out.Len() <= 4096
}

func scopeConfigValueAt(values map[string]any, key string) any {
	if value, found := values[key]; found {
		return value
	}
	return scopeConfigAbsent{}
}

func scopeConfigDisplay(manifest bool, fields []string, value any) (string, bool) {
	switch v := value.(type) {
	case scopeConfigAbsent:
		return "", true
	case nil:
		return "null", true
	case bool:
		return fmt.Sprint(v), true
	case json.Number, int, int64, uint64, float64:
		text := fmt.Sprint(v)
		if len(text) > 12 {
			return "<number>", true
		}
		return text, true
	case string:
		if manifest && scopeConfigVersion.MatchString(v) {
			if len(fields) == 1 && fields[0] == "version" {
				return v, true
			}
			if len(fields) == 2 {
				switch fields[0] {
				case "dependencies", "devDependencies", "optionalDependencies", "peerDependencies":
					return v, true
				}
			}
		}
		return "<string>", true
	case map[string]any:
		return "<object>", true
	case []any:
		return "<array>", true
	default:
		return "", false
	}
}
