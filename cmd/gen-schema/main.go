package main

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type ParamSchema struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	In          string   `json:"in"` // query, form, file, body
	Required    bool     `json:"required,omitempty"`
	Flag        string   `json:"flag,omitempty"`
	Description string   `json:"description,omitempty"`
	ModelRef    string   `json:"model_ref,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumDesc    string   `json:"enum_desc,omitempty"`
}

type FieldSchema struct {
	JSONName    string   `json:"json_name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	ModelRef    string   `json:"model_ref,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumDesc    string   `json:"enum_desc,omitempty"`
}

type ModelSchema struct {
	Name        string        `json:"name"`
	Kind        string        `json:"kind"` // struct | enum
	Description string        `json:"description,omitempty"`
	Fields      []FieldSchema `json:"fields,omitempty"`
	Enum        []string      `json:"enum,omitempty"`
}

type EndpointSchema struct {
	ID          string        `json:"id"`      // e.g. project.create.v3.0
	Domain      string        `json:"domain"`  // project, promotion, material, asset, account, fund, audience, comment, report, oauth, tools
	Version     string        `json:"version"` // v3.0, 2, oauth2
	Method      string        `json:"method"`  // GET, POST
	Path        string        `json:"path"`    // /open_api/v3.0/project/create/
	ContentType string        `json:"content_type"`
	Description string        `json:"description,omitempty"`
	Risk        string        `json:"risk"` // read | write | spend-write | destructive-write
	BatchCap    int           `json:"batch_cap,omitempty"`
	Params      []ParamSchema `json:"params,omitempty"`
	BodyModel   string        `json:"body_model,omitempty"`
	DocURL      string        `json:"doc_url"`
}

type Catalog struct {
	SourceSDK     string                    `json:"source_sdk"`
	TotalSDKFiles int                       `json:"total_sdk_files"`
	EndpointCount int                       `json:"endpoint_count"`
	ModelCount    int                       `json:"model_count"`
	Endpoints     []EndpointSchema          `json:"endpoints"`
	Models        map[string]ModelSchema    `json:"models"`
}

var (
	rePath        = regexp.MustCompile(`localVarPath\s*:=\s*localBasePath\s*\+\s*"([^"]+)"`)
	reMethod      = regexp.MustCompile(`localVarHTTPMethod\s*=\s*http\.Method(Get|Post|Put|Delete)`)
	reContentType = regexp.MustCompile(`localVarHTTPContentTypes\s*:=\s*\[\]string\{"([^"]+)"`)
	reQueryParam  = regexp.MustCompile(`parameterAddToHeaderOrQuery\(\s*localVarQueryParams\s*,\s*"([^"]+)"\s*,\s*r\.(\w+)`)
	reFormParam   = regexp.MustCompile(`parameterAddToHeaderOrQuery\(\s*localVarFormParams\s*,\s*"([^"]+)"\s*,\s*r\.(\w+)`)
	reFormFile    = regexp.MustCompile(`formFiles\["([^"]+)"\]\s*=\s*r\.(\w+)`)
	rePostBody    = regexp.MustCompile(`localVarPostBody\s*=\s*r\.(\w+)`)
	reRequired    = regexp.MustCompile(`if\s+r\.(\w+)\s*==\s*nil\s*\{\s*return[^}]+ReportError\("[^"]*is required`)
	reJSONTag     = regexp.MustCompile(`json:"([^"]+)"`)
)

func main() {
	sdkDir := flag.String("sdk", ".sdk_cache/ad_open_sdk_go", "path to ad_open_sdk_go")
	outPath := flag.String("out", "internal/schema/catalog.json.gz", "output gzipped catalog path")
	flag.Parse()

	// 1. Parse all models first
	modelsDir := filepath.Join(*sdkDir, "models")
	allModels, err := parseAllModels(modelsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse models failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Parsed %d raw SDK models\n", len(allModels))

	// 2. Parse all API files and filter to Advertising + Game UA domains
	apiDir := filepath.Join(*sdkDir, "api")
	entries, err := os.ReadDir(apiDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read api dir failed: %v\n", err)
		os.Exit(1)
	}

	var endpoints []EndpointSchema
	totalSDK := 0
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || !strings.HasPrefix(ent.Name(), "api_") {
			continue
		}
		totalSDK++
		ep, ok := parseAPIFile(filepath.Join(apiDir, ent.Name()), allModels)
		if !ok {
			continue
		}
		if !isIncludedADPath(ep.Path) {
			continue
		}
		endpoints = append(endpoints, ep)
	}

	// Ensure core OAuth2 endpoints are always present (SDK handles OAuth separately or under oauth2/)
	endpoints = ensureOAuthEndpoints(endpoints)

	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].Domain != endpoints[j].Domain {
			return endpoints[i].Domain < endpoints[j].Domain
		}
		return endpoints[i].Path < endpoints[j].Path
	})

	// 3. Retain only models transitively referenced by included endpoints (keeps binary lean!)
	usedModels := make(map[string]ModelSchema)
	var collect func(name string, depth int)
	collect = func(name string, depth int) {
		if name == "" || depth > 8 {
			return
		}
		if _, seen := usedModels[name]; seen {
			return
		}
		m, ok := allModels[name]
		if !ok {
			return
		}
		usedModels[name] = m
		for _, f := range m.Fields {
			if f.ModelRef != "" {
				collect(f.ModelRef, depth+1)
			}
		}
	}
	for _, ep := range endpoints {
		if ep.BodyModel != "" {
			collect(ep.BodyModel, 0)
		}
		for _, p := range ep.Params {
			if p.ModelRef != "" {
				collect(p.ModelRef, 0)
			}
		}
	}

	cat := Catalog{
		SourceSDK:     "github.com/oceanengine/ad_open_sdk_go",
		TotalSDKFiles: totalSDK,
		EndpointCount: len(endpoints),
		ModelCount:    len(usedModels),
		Endpoints:     endpoints,
		Models:        usedModels,
	}

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir failed: %v\n", err)
		os.Exit(1)
	}
	f, err := os.Create(*outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create out failed: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()

	gz, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(cat); err != nil {
		fmt.Fprintf(os.Stderr, "encode failed: %v\n", err)
		os.Exit(1)
	}
	if err := gz.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "gzip close failed: %v\n", err)
		os.Exit(1)
	}

	st, _ := os.Stat(*outPath)
	// Domain breakdown summary
	counts := map[string]int{}
	for _, ep := range endpoints {
		counts[ep.Domain]++
	}
	fmt.Printf("Generated %s: %d AD endpoints (from %d SDK files), %d referenced models, %d KB gzipped\n",
		*outPath, len(endpoints), totalSDK, len(usedModels), st.Size()/1024)
	var keys []string
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %-12s : %d\n", k, counts[k])
	}
}

func isIncludedADPath(p string) bool {
	// Exclude non-AD Ocean Engine business lines (Qianchuan e-commerce, Star/Xingtu, Local Life, Enterprise, DouPlus, ServeMarket, Brand)
	excludes := []string{
		"/qianchuan/", "/star/", "/local/", "/enterprise/", "/douplus/",
		"/servemarket/", "/brand/", "/shop/", "/clue/", "/yuntu/",
		"/cg_transfer/", "/business_platform/", "/security/", "/qianzhan/",
		"/shared_wallet/", "/fund_shared/", "/subscribe/", "/remittance/",
		"/dpa/", "/playable_grant/", "/carousel/",
	}
	low := strings.ToLower(p)
	for _, ex := range excludes {
		if strings.Contains(low, ex) {
			return false
		}
	}
	// Include core Ocean Engine AD v3.0 & v2 advertising/dependency paths
	includes := []string{
		"/open_api/oauth2/",
		"/open_api/v3.0/project/",
		"/open_api/v3.0/std_project/",
		"/open_api/v3.0/uni_project/",
		"/open_api/v3.0/oc_project/",
		"/open_api/v3.0/promotion/",
		"/open_api/v3.0/material/",
		"/open_api/v3.0/native_anchor/",
		"/open_api/v3.0/audience_package/",
		"/open_api/v3.0/report/",
		"/open_api/v3.0/tools/",
		"/open_api/v3.0/event_manager/",
		"/open_api/v3.0/file/",
		"/open_api/v3.0/blueflow/",
		"/open_api/v3.0/budget_group/",
		"/open_api/v3.0/diagnosis",
		"/open_api/2/advertiser/",
		"/open_api/2/ebp/",
		"/open_api/2/customer_center/",
		"/open_api/2/majordomo/",
		"/open_api/2/agent/advertiser/",
		"/open_api/2/file/",
		"/open_api/2/event_manager/",
		"/open_api/2/tools/app_management/",
		"/open_api/2/tools/event/",
		"/open_api/2/tools/video_cover/",
		"/open_api/2/tools/aweme_auth_list/",
		"/open_api/2/tools/region/",
		"/open_api/2/tools/industry/",
		"/open_api/2/tools/interest_action/",
		"/open_api/2/tools/site/",
		"/open_api/2/tools/estimate_audience/",
		"/open_api/2/tools/comment/",
		"/open_api/2/tools/ad_convert/",
		"/open_api/2/tools/playable/",
		"/open_api/2/assets/creative_component/",
		"/open_api/2/audience_package/",
		"/open_api/2/dmp/",
		"/open_api/2/report/",
	}
	for _, inc := range includes {
		if strings.HasPrefix(low, inc) {
			return true
		}
	}
	return false
}

func classifyDomain(p string) string {
	low := strings.ToLower(p)
	switch {
	case strings.Contains(low, "/oauth2/"):
		return "oauth"
	case strings.Contains(low, "/advertiser/fund/") || strings.Contains(low, "/advertiser/budget/") ||
		strings.Contains(low, "/advertiser/update/budget/") || strings.Contains(low, "/transferable_fund/"):
		return "fund"
	case strings.Contains(low, "/ebp/") || strings.Contains(low, "/customer_center/") ||
		strings.Contains(low, "/majordomo/") || strings.Contains(low, "/agent/advertiser/") ||
		strings.Contains(low, "/advertiser/"):
		return "account"
	case strings.Contains(low, "/app_management/") || strings.Contains(low, "/event_manager/") ||
		strings.Contains(low, "/tools/event/") || strings.Contains(low, "/wechat_game/") ||
		strings.Contains(low, "/micro_game/") || strings.Contains(low, "/tools/ad_convert/"):
		return "asset"
	case strings.Contains(low, "/file/") || strings.Contains(low, "/material/") ||
		strings.Contains(low, "/video_cover/") || strings.Contains(low, "/native_anchor/") ||
		strings.Contains(low, "/aweme_auth_list/") || strings.Contains(low, "/creative_component/") ||
		strings.Contains(low, "/playable/"):
		return "material"
	case strings.Contains(low, "/audience_package/") || strings.Contains(low, "/dmp/") ||
		strings.Contains(low, "/tools/region/") || strings.Contains(low, "/tools/industry/") ||
		strings.Contains(low, "/interest_action/") || strings.Contains(low, "/tools/site/") ||
		strings.Contains(low, "/estimate_audience/"):
		return "audience"
	case strings.Contains(low, "/project/") || strings.Contains(low, "/std_project/") ||
		strings.Contains(low, "/uni_project/") || strings.Contains(low, "/oc_project/") ||
		strings.Contains(low, "/budget_group/"):
		return "project"
	case strings.Contains(low, "/promotion/"):
		return "promotion"
	case strings.Contains(low, "/tools/comment"):
		return "comment"
	case strings.Contains(low, "/report/"):
		return "report"
	default:
		return "tools"
	}
}

func classifyRisk(method, path string) string {
	if method == "GET" {
		return "read"
	}
	low := strings.ToLower(path)
	if strings.Contains(low, "/delete") || strings.Contains(low, "/cancel") {
		return "destructive-write"
	}
	if strings.Contains(low, "/budget/") || strings.Contains(low, "/bid/") ||
		strings.Contains(low, "/deepbid/") || strings.Contains(low, "/cpa_bid/") ||
		strings.Contains(low, "/roigoal/") || strings.Contains(low, "/status/update") ||
		strings.Contains(low, "/project/create") || strings.Contains(low, "/project/update") ||
		strings.Contains(low, "/promotion/create") || strings.Contains(low, "/promotion/update") ||
		strings.Contains(low, "/schedule_time/update") || strings.Contains(low, "/advertiser/update/budget") {
		return "spend-write"
	}
	return "write"
}

func inferBatchCap(path string) int {
	low := strings.ToLower(path)
	switch {
	case strings.Contains(low, "/v3.0/project/status/update") ||
		strings.Contains(low, "/v3.0/project/budget/update") ||
		strings.Contains(low, "/v3.0/project/delete") ||
		strings.Contains(low, "/v3.0/promotion/status/update") ||
		strings.Contains(low, "/v3.0/promotion/budget/update") ||
		strings.Contains(low, "/v3.0/promotion/bid/update") ||
		strings.Contains(low, "/v3.0/promotion/deepbid/update") ||
		strings.Contains(low, "/v3.0/promotion/delete") ||
		strings.Contains(low, "/v3.0/promotion/reject_reason/get"):
		return 10
	case strings.Contains(low, "/file/material/bind"):
		return 50
	case strings.Contains(low, "/v3.0/project/list") ||
		strings.Contains(low, "/v3.0/promotion/list") ||
		strings.Contains(low, "/v3.0/report/custom/get"):
		return 100
	default:
		return 0
	}
}

func makeEndpointID(p string) (string, string) {
	trimmed := strings.Trim(p, "/")
	parts := strings.Split(trimmed, "/")
	// Expected: open_api / <ver> / <rest...>
	ver := "v2"
	rest := parts
	if len(parts) >= 3 && parts[0] == "open_api" {
		ver = parts[1]
		rest = parts[2:]
	}
	id := strings.Join(rest, ".") + "." + ver
	return id, ver
}

func parseAPIFile(path string, models map[string]ModelSchema) (EndpointSchema, bool) {
	srcBytes, err := os.ReadFile(path)
	if err != nil {
		return EndpointSchema{}, false
	}
	src := string(srcBytes)

	pm := rePath.FindStringSubmatch(src)
	mm := reMethod.FindStringSubmatch(src)
	if pm == nil || mm == nil {
		return EndpointSchema{}, false
	}
	apiPath := pm[1]
	method := strings.ToUpper(mm[1])
	ct := "application/json"
	if cm := reContentType.FindStringSubmatch(src); cm != nil {
		ct = cm[1]
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, srcBytes, parser.ParseComments)
	if err != nil {
		return EndpointSchema{}, false
	}

	// Collect request struct field types & setter comments
	fieldTypes := map[string]string{}
	fieldDocs := map[string]string{}
	var desc string

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if strings.HasPrefix(ts.Name.Name, "Api") && strings.HasSuffix(ts.Name.Name, "Request") {
					if st, ok := ts.Type.(*ast.StructType); ok {
						for _, f := range st.Fields.List {
							if len(f.Names) == 0 {
								continue
							}
							fname := f.Names[0].Name
							if fname == "ctx" || fname == "ApiService" {
								continue
							}
							fieldTypes[fname] = exprToType(f.Type)
						}
					}
				}
			}
		case *ast.FuncDecl:
			if d.Doc != nil && (d.Name.Name == "Get" || d.Name.Name == "Post") {
				lines := strings.Split(strings.TrimSpace(d.Doc.Text()), "\n")
				for _, ln := range lines {
					ln = strings.TrimSpace(ln)
					if ln == "" || strings.HasPrefix(ln, "OpenApi") || strings.HasPrefix(ln, "@") {
						continue
					}
					desc = ln
					break
				}
			} else if d.Recv != nil && d.Doc != nil && d.Name.Name != "Execute" && d.Name.Name != "AccessToken" && d.Name.Name != "WithLog" {
				lowerField := strings.ToLower(d.Name.Name[:1]) + d.Name.Name[1:]
				docTxt := strings.TrimSpace(d.Doc.Text())
				if docTxt != "" {
					fieldDocs[lowerField] = strings.ReplaceAll(docTxt, "\n", " ")
				}
			}
		}
	}

	reqFields := map[string]bool{}
	for _, m := range reRequired.FindAllStringSubmatch(src, -1) {
		reqFields[m[1]] = true
	}

	var params []ParamSchema
	seen := map[string]bool{}
	addParam := func(wireName, goField, in string) {
		if seen[wireName] {
			return
		}
		seen[wireName] = true
		rawType := fieldTypes[goField]
		cleanType, ref := simplifyType(rawType, models)
		p := ParamSchema{
			Name:        wireName,
			Type:        cleanType,
			In:          in,
			Required:    reqFields[goField],
			Flag:        "--" + strings.ReplaceAll(wireName, "_", "-"),
			Description: fieldDocs[goField],
			ModelRef:    ref,
		}
		if ref != "" {
			if m, ok := models[ref]; ok && m.Kind == "enum" {
				p.Enum = m.Enum
				p.EnumDesc = m.Description
				p.ModelRef = ""
			}
		}
		params = append(params, p)
	}

	for _, m := range reQueryParam.FindAllStringSubmatch(src, -1) {
		addParam(m[1], m[2], "query")
	}
	for _, m := range reFormParam.FindAllStringSubmatch(src, -1) {
		addParam(m[1], m[2], "form")
	}
	for _, m := range reFormFile.FindAllStringSubmatch(src, -1) {
		addParam(m[1], m[2], "file")
	}

	bodyModel := ""
	if bm := rePostBody.FindStringSubmatch(src); bm != nil {
		raw := strings.TrimPrefix(fieldTypes[bm[1]], "*")
		if _, ok := models[raw]; ok {
			bodyModel = raw
		}
	}

	id, ver := makeEndpointID(apiPath)
	return EndpointSchema{
		ID:          id,
		Domain:      classifyDomain(apiPath),
		Version:     ver,
		Method:      method,
		Path:        apiPath,
		ContentType: ct,
		Description: desc,
		Risk:        classifyRisk(method, apiPath),
		BatchCap:    inferBatchCap(apiPath),
		Params:      params,
		BodyModel:   bodyModel,
		DocURL:      "https://open.oceanengine.com/labels/7/docs",
	}, true
}

func parseAllModels(modelsDir string) (map[string]ModelSchema, error) {
	entries, err := os.ReadDir(modelsDir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ModelSchema, len(entries))
	fset := token.NewFileSet()

	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		// Skip response-only models to keep AST pass fast and focused on inputs/filters/enums
		if strings.Contains(ent.Name(), "_response") {
			continue
		}
		p := filepath.Join(modelsDir, ent.Name())
		file, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			continue
		}
		var typeName, typeKind, typeDesc string
		var fields []FieldSchema
		var enums []string

		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			if gd.Tok == token.TYPE {
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					typeName = ts.Name.Name
					if gd.Doc != nil {
						typeDesc = cleanTypeDoc(gd.Doc.Text(), typeName)
					}
					switch st := ts.Type.(type) {
					case *ast.StructType:
						typeKind = "struct"
						for _, f := range st.Fields.List {
							if f.Tag == nil {
								continue
							}
							jm := reJSONTag.FindStringSubmatch(f.Tag.Value)
							if jm == nil {
								continue
							}
							tagParts := strings.Split(jm[1], ",")
							jname := tagParts[0]
							if jname == "" || jname == "-" {
								continue
							}
							omitempty := false
							for _, tp := range tagParts[1:] {
								if tp == "omitempty" {
									omitempty = true
								}
							}
							rawType := exprToType(f.Type)
							isPtr := strings.HasPrefix(rawType, "*")
							req := !omitempty && !isPtr
							doc := ""
							if f.Doc != nil {
								doc = strings.TrimSpace(strings.ReplaceAll(f.Doc.Text(), "\n", " "))
							}
							fields = append(fields, FieldSchema{
								JSONName:    jname,
								Type:        rawType,
								Required:    req,
								Description: doc,
							})
						}
					case *ast.Ident:
						typeKind = "enum"
					}
				}
			} else if gd.Tok == token.CONST {
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, val := range vs.Values {
						if bl, ok := val.(*ast.BasicLit); ok {
							enums = append(enums, strings.Trim(bl.Value, `"`))
						}
					}
				}
			}
		}

		if typeName != "" {
			if typeKind == "enum" && len(enums) == 0 {
				continue
			}
			out[typeName] = ModelSchema{
				Name:        typeName,
				Kind:        typeKind,
				Description: typeDesc,
				Fields:      fields,
				Enum:        enums,
			}
		}
	}

	// Second pass: resolve field ModelRef & inline enum values
	for name, m := range out {
		if m.Kind != "struct" {
			continue
		}
		for i, f := range m.Fields {
			clean, ref := simplifyType(f.Type, out)
			m.Fields[i].Type = clean
			if ref != "" {
				if rm, ok := out[ref]; ok && rm.Kind == "enum" {
					m.Fields[i].Enum = rm.Enum
					if m.Fields[i].Description == "" {
						m.Fields[i].Description = rm.Description
					}
				} else {
					m.Fields[i].ModelRef = ref
				}
			}
		}
		out[name] = m
	}

	return out, nil
}

func cleanTypeDoc(doc, name string) string {
	s := strings.TrimSpace(strings.ReplaceAll(doc, "\n", " "))
	s = strings.TrimPrefix(s, name)
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "struct for ") {
		return ""
	}
	return s
}

func exprToType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + exprToType(t.X)
	case *ast.ArrayType:
		return "[]" + exprToType(t.Elt)
	case *ast.MapType:
		return "map[" + exprToType(t.Key) + "]" + exprToType(t.Value)
	case *ast.SelectorExpr:
		return exprToType(t.X) + "." + t.Sel.Name
	case *ast.InterfaceType:
		return "any"
	default:
		return "any"
	}
}

func simplifyType(raw string, models map[string]ModelSchema) (string, string) {
	s := strings.TrimPrefix(raw, "*")
	isArr := false
	if strings.HasPrefix(s, "[]") {
		isArr = true
		s = strings.TrimPrefix(s, "[]")
		s = strings.TrimPrefix(s, "*")
	}
	base := s
	ref := ""
	switch s {
	case "string":
		base = "string"
	case "int", "int32", "int64":
		base = "int64"
	case "float32", "float64":
		base = "number"
	case "bool":
		base = "boolean"
	case "FormFileInfo":
		base = "file"
	default:
		if m, ok := models[s]; ok {
			if m.Kind == "enum" {
				base = "string"
				ref = s
			} else {
				base = "object"
				ref = s
			}
		} else {
			base = s
		}
	}
	if isArr {
		return "array<" + base + ">", ref
	}
	return base, ref
}

func ensureOAuthEndpoints(eps []EndpointSchema) []EndpointSchema {
	have := map[string]bool{}
	for _, ep := range eps {
		have[ep.Path] = true
	}
	extras := []EndpointSchema{
		{
			ID:          "oauth2.access_token.oauth2",
			Domain:      "oauth",
			Version:     "oauth2",
			Method:      "POST",
			Path:        "/open_api/oauth2/access_token/",
			ContentType: "application/json",
			Description: "使用授权码 auth_code 换取 access_token(24h) 与 refresh_token(30d)",
			Risk:        "write",
			Params: []ParamSchema{
				{Name: "app_id", Type: "int64", In: "body", Required: true, Description: "开放平台应用 AppID"},
				{Name: "secret", Type: "string", In: "body", Required: true, Description: "开放平台应用 Secret"},
				{Name: "auth_code", Type: "string", In: "body", Required: true, Description: "OAuth 回调授权码"},
			},
			DocURL: "https://open.oceanengine.com/labels/7/docs/1696710505596940",
		},
		{
			ID:          "oauth2.refresh_token.oauth2",
			Domain:      "oauth",
			Version:     "oauth2",
			Method:      "POST",
			Path:        "/open_api/oauth2/refresh_token/",
			ContentType: "application/json",
			Description: "刷新 access_token 与 refresh_token（注意：单次刷新后旧 token 立即失效，必须加跨进程锁）",
			Risk:        "write",
			Params: []ParamSchema{
				{Name: "app_id", Type: "int64", In: "body", Required: true, Description: "开放平台应用 AppID"},
				{Name: "secret", Type: "string", In: "body", Required: true, Description: "开放平台应用 Secret"},
				{Name: "refresh_token", Type: "string", In: "body", Required: true, Description: "有效 refresh_token"},
			},
			DocURL: "https://open.oceanengine.com/labels/7/docs/1696710506097679",
		},
		{
			ID:          "oauth2.advertiser.get.oauth2",
			Domain:      "oauth",
			Version:     "oauth2",
			Method:      "GET",
			Path:        "/open_api/oauth2/advertiser/get/",
			ContentType: "application/json",
			Description: "获取当前授权 Token 下的全部已授权广告主/纵横账户列表",
			Risk:        "read",
			Params: []ParamSchema{
				{Name: "access_token", Type: "string", In: "query", Required: true, Flag: "--access-token"},
			},
			DocURL: "https://open.oceanengine.com/labels/7/docs/1696710506574848",
		},
	}
	for _, ex := range extras {
		if !have[ex.Path] {
			eps = append(eps, ex)
		}
	}
	return eps
}
