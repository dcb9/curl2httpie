package connector

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"strings"

	"github.com/dcb9/curl2httpie/curl"
	"github.com/dcb9/curl2httpie/httpie"
	curlTransformer "github.com/dcb9/curl2httpie/transformers/curl"
)

func Httpie2Curl(args []string) (cmdStringer fmt.Stringer, warningMessages []WarningMessage, err error) {
	httpieInstance, err := httpie.NewCmdLineByArgs(args)
	if err != nil {
		return
	}

	curlCmdLine := curl.NewCmdLine()
	if len(httpieInstance.URL) > 0 {
		curlCmdLine.URL = curlTransformer.TransURL(httpieInstance.URL)
	}
	if method := httpieInstance.Method; method != nil && string(*method) != "GET" {
		curlCmdLine.Options = append(curlCmdLine.Options, curl.NewRequest(string(*method)))
	}

	isJSONContentType := true
	// flags
	for _, f := range httpieInstance.Flags {
		if f.Long == "form" {
			isJSONContentType = false
			continue
		}

		t, ok := httpieFlag2CurlOptionTransformerMap[f.Long]
		if !ok {
			warningMessages = append(
				warningMessages,
				WarningMessage(fmt.Sprintf(`skipped: flag "%s" is not supported.`, f.Long)),
			)

			t = curlTransformer.Noop
		}
		t(curlCmdLine, f)
	}

	data := make(map[string]interface{})
	hasData := false
	queries := make([]string, 0)
	fieldOrder := make([]string, 0)
	for _, i := range httpieInstance.Items {
		switch i.S {
		case httpie.SEP_URL_PARAM:
			queries = append(queries, fmt.Sprintf("%s=%s", i.K, i.V))
		case httpie.SEP_HEADER:
			curlCmdLine.Options = append(curlCmdLine.Options, curl.NewHeader(i.K, i.V))
		case httpie.SEP_FILE:
			if isJSONContentType {
				warningMessages = append(
					warningMessages,
					WarningMessage("skipped: file field could not be with JSON content-type"),
				)
			} else {
				hasData = true
				curlCmdLine.Options = append(curlCmdLine.Options, curl.NewForm(fmt.Sprintf(`%s=@"%s"`, i.K, i.V)))
			}
		case httpie.SEP_DATA:
			hasData = true
			fieldOrder = append(fieldOrder, i.K)
			if i.V[0] == '@' {
				var bytes []byte
				bytes, err = getFileContent(i.V[1:])
				if err != nil {
					return
				}
				data[i.K] = string(bytes)
			} else {
				data[i.K] = i.V
			}
		case httpie.SEP_JSON:
			hasData = true
			fieldOrder = append(fieldOrder, i.K)
			if i.V[0] == '@' {
				var bytes []byte
				bytes, err = getFileContent(i.V[1:])
				if err != nil {
					return
				}
				data[i.K] = bytes
			} else {
				data[i.K] = json.RawMessage([]byte(i.V))
			}
		}
	}
	if len(queries) > 0 {
		curlCmdLine.URL = fmt.Sprintf("%s?%s", curlCmdLine.URL, strings.Join(queries, "&"))
	}

	if hasData {
		if isJSONContentType {
			body, err := jsonObject(data, fieldOrder)
			if err != nil {
				return nil, nil, err
			}
			bs, err := json.Marshal(body)
			if err != nil {
				return nil, nil, err
			}
			curlCmdLine.Options = append(curlCmdLine.Options, curl.NewJSONHeader(), curl.NewData(string(bs)))
		} else {
			fields := make([]string, 0, len(data))
			for _, key := range fieldOrder {
				fields = append(fields, fmt.Sprintf("%s=%s", key, data[key]))
			}
			curlCmdLine.Options = append(curlCmdLine.Options, curl.NewData(strings.Join(fields, "&")))
		}
	}

	if httpieInstance.IsHttps &&
		!strings.HasPrefix(curlCmdLine.URL, "https://") &&
		!strings.HasPrefix(curlCmdLine.URL, "http://") {
		curlCmdLine.URL = "https://" + curlCmdLine.URL
	}
	cmdStringer = curlCmdLine.NewStringer(true)

	return
}

var httpieFlag2CurlOptionTransformerMap = map[string]curlTransformer.FlagTransformer{
	"auth":          curlTransformer.Auth,
	"auth-type":     curlTransformer.AuthType,
	"proxy":         curlTransformer.Proxy,
	"follow":        curlTransformer.Follow,
	"max-redirects": curlTransformer.MaxRedirects,
	"timeout":       curlTransformer.Timeout,
}

func getFileContent(filename string) ([]byte, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}

	return ioutil.ReadAll(f)
}

// jsonObject expands HTTPie object paths such as user[address][city].
// Form fields never pass through this conversion.
func jsonObject(data map[string]interface{}, fields []string) (map[string]interface{}, error) {
	root := make(map[string]interface{})
	for _, key := range fields {
		obj := root
		path := objectPath(key)
		for _, part := range path[:len(path)-1] {
			if _, ok := obj[part]; !ok {
				obj[part] = make(map[string]interface{})
			}
			child, ok := obj[part].(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("conflicting JSON field %q", key)
			}
			obj = child
		}
		leaf := path[len(path)-1]
		if _, ok := obj[leaf].(map[string]interface{}); ok {
			return nil, fmt.Errorf("conflicting JSON field %q", key)
		}
		obj[leaf] = data[key]
	}
	return root, nil
}

func objectPath(key string) []string {
	name, rest, ok := strings.Cut(key, "[")
	if !ok || name == "" || !strings.HasSuffix(rest, "]") || strings.ContainsAny(name, "]\\") {
		return []string{key}
	}
	parts := strings.Split(strings.TrimSuffix(rest, "]"), "][")
	for _, part := range parts {
		// Leave array notation and escaped or malformed keys untouched.
		if strings.Trim(part, "0123456789") == "" || strings.ContainsAny(part, "[]\\") {
			return []string{key}
		}
	}
	return append([]string{name}, parts...)
}
