// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package settings

// SecretNames calls found with the name of each secret that settings or an environment
// ask for, as ParamsToEnv reads them.
func SecretNames(from map[string]any, found func(name string)) {
	for key, value := range from {
		if key != "" {
			secretNames(value, found)
		}
	}
}

func secretNames(value any, found func(name string)) {
	switch value := value.(type) {
	case map[string]any:
		if asked, ok := value["from_secret"]; ok {
			if name, ok := asked.(string); ok {
				found(name)
			}
			return
		}
		for _, v := range value {
			secretNames(v, found)
		}
	case []any:
		for _, v := range value {
			secretNames(v, found)
		}
	}
}
