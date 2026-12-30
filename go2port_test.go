package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"text/template"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/sumdb/dirhash"
)

func TestResolveLegacyModules(t *testing.T) {
	goMod := []byte(`module example.test/app

go 1.16

require example.test/tool v1.0.0
`)
	metadataMod := "module example.test/metadata\n\ngo 1.16\n"
	const v100 = `{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}`
	const v110 = `{"Version":"v1.1.0","Time":"2024-02-01T00:00:00Z"}`
	proxyFiles := map[string]string{
		"/example.test/tool/@v/v1.0.0.mod": `module example.test/tool

go 1.16

require (
	example.test/indirect v1.1.0
	example.test/metadata v1.0.0
)
`,
		"/example.test/indirect/@v/v1.1.0.mod":  "module example.test/indirect\n\ngo 1.16\n",
		"/example.test/metadata/@v/v1.0.0.mod":  metadataMod,
		"/example.test/tool/@v/v1.0.0.info":     v100,
		"/example.test/indirect/@v/v1.1.0.info": v110,
		"/example.test/metadata/@v/v1.0.0.info": v100,
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, ok := proxyFiles[r.URL.Path]; ok {
			io.WriteString(w, data)
			return
		}
		http.NotFound(w, r)
	}))
	defer proxy.Close()
	t.Setenv("GOPROXY", proxy.URL)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOMODCACHE", t.TempDir())

	file, err := modfile.Parse("go.mod", goMod, nil)
	if err != nil {
		t.Fatal(err)
	}
	metadataSum, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(metadataMod)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const archiveSum = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	goSum := []byte(fmt.Sprintf(`example.test/indirect v1.0.0 %[1]s
example.test/indirect v1.3.0 %[1]s
example.test/metadata v1.0.0/go.mod %[2]s
`, archiveSum, metadataSum))

	for _, tc := range []struct {
		name string
		sums []byte
		want []Dependency
	}{
		{
			name: "selects indirectly required version and ignores metadata-only entries",
			sums: goSum,
			want: []Dependency{
				{Name: "example.test/tool", Version: "v1.0.0"},
				{Name: "example.test/indirect", Version: "v1.1.0"},
			},
		},
		{
			name: "resolves the selected graph without go.sum",
			want: []Dependency{
				{Name: "example.test/tool", Version: "v1.0.0"},
				{Name: "example.test/metadata", Version: "v1.0.0"},
				{Name: "example.test/indirect", Version: "v1.1.0"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modules, err := resolveLegacyModules(goMod, tc.sums, file)
			if err != nil {
				t.Fatal(err)
			}
			got, err := dependenciesFromModules(modules)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("dependencies = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestGenerate(t *testing.T) {
	pkg, err := newPackage("github.com/golang/mod", "v0.35.0")
	if err != nil {
		t.Fatalf("newPackage failed: %v", err)
	}
	out, err := generateOne(pkg, portfileTemplate, "")
	if err != nil {
		t.Fatalf("generateOne failed: %v", err)
	}
	expected := `# -*- coding: utf-8; mode: tcl; tab-width: 4; indent-tabs-mode: nil; c-basic-offset: 4 -*- vim:fenc=utf-8:ft=tcl:et:sw=4:ts=4:sts=4

PortSystem          1.0
PortGroup           golang 1.0

go.setup            github.com/golang/mod 0.35.0 v
categories
maintainers
license

description

long_description

checksums           ${distname}${extract.suffix} \
                        rmd160  4f0799514346692c4b4e5d43965cd27b35e31888 \
                        sha256  2267c3c122d5079e51869803d23beae9a80f924637020cbdd5cadafa9b46ec5a \
                        size    126356

go.vendors          golang.org/x/tools \
                        lock    v0.43.0 \
                        rmd160  b377118e8dad709371911d0d4dafc81449b4cfc1 \
                        sha256  8a769c286f139902573535c395226b82e8469cbc4f1a07dcdb1bc728d393e74b \
                        size    8386374

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`
	if !bytes.Equal(out, []byte(expected)) {
		t.Fatalf("unexpected output:\n--- got ---\n%s\n--- want ---\n%s", out, expected)
	}
}

func TestGoMod(t *testing.T) {
	goMod := []byte(`
module example.com/foo

go 1.20

require (
	cloud.google.com/go/compute/metadata v0.9.0
	github.com/blang/semver v3.5.1+incompatible
	github.com/charmbracelet/x/ansi v0.11.6
	github.com/mholt/acmez/v3 v3.1.6
	go.yaml.in/yaml/v2 v2.4.4
	sigs.k8s.io/structured-merge-diff/v6 v6.3.0
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.7.16
	golang.org/x/tools/go/packages/packagestest v0.1.1-deprecated
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260226221140-a57be14db171
	software.sslmate.com/src/go-pkcs12 v0.7.0
)
`)
	file, err := modfile.Parse("go.mod", goMod, nil)
	if err != nil {
		t.Fatalf("modfile.Parse failed: %v", err)
	}
	deps, err := dependenciesFromModules(moduleRequirements(file))
	if err != nil {
		t.Fatalf("dependenciesFromModules failed: %v", err)
	}

	out := goVendors(deps)

	expected := `go.vendors          software.sslmate.com/src/go-pkcs12 \
                        repo    github.com/SSLMate/go-pkcs12 \
                        lock    v0.7.0 \
                        rmd160  3d566facaee53542eb98be8f14a15ec8f05c17e1 \
                        sha256  87fac4bb17557893140fd64d01640fe5e5baa76578444ffc5150ca60a2edee9e \
                        size    48764 \
                    sigs.k8s.io/structured-merge-diff/v6 \
                        repo    github.com/kubernetes-sigs/structured-merge-diff \
                        lock    v6.3.0 \
                        rmd160  edb2cdd7f5b865e96be7afe07ca55849b95b907b \
                        sha256  3ace9bd2a9cbac2df362d050f09801c42226425e09c0d0efbcb643e645844d14 \
                        size    257515 \
                    google.golang.org/genproto/googleapis/rpc \
                        repo    github.com/googleapis/go-genproto \
                        lock    a57be14db171 \
                        rmd160  53db77ff43de5bf4a76a4542eec698b7f8f74b95 \
                        sha256  8f002c05d8a36cbbe77fe8b648769fe53ad81f4df18e065e9da3128d374159f4 \
                        size    5932507 \
                    golang.org/x/tools/go/packages/packagestest \
                        lock    go/packages/packagestest/v0.1.1-deprecated \
                        rmd160  52166f3619102b9e082f1a153baefc1406910036 \
                        sha256  a77776ff38a217749e085be1548562fbced6d78196fced167967159589380516 \
                        size    8177810 \
                    go.yaml.in/yaml/v2 \
                        repo    github.com/yaml/go-yaml \
                        lock    v2.4.4 \
                        rmd160  34f7b53530e25a9329540afe8496e466cb1bd355 \
                        sha256  2f8f759505d5924915293b25c45cc80691c66ceaf4773c7f8dfbb23316991643 \
                        size    73836 \
                    github.com/mholt/acmez/v3 \
                        lock    v3.1.6 \
                        rmd160  3338ef993c24ea80118ad7171ade9167d67cb34c \
                        sha256  a35db0f698c5585d682a7ac18117d55c2d08680f8caca0612aa718fcd14f0e9c \
                        size    67607 \
                    github.com/charmbracelet/x/ansi \
                        lock    ansi/v0.11.6 \
                        rmd160  00a4a0fd678c64f7e0fc0d70de62594737aed28e \
                        sha256  920fd5e616a1749dbb80b483360db378ee9db96ed120900814ae963a4a259b05 \
                        size    518326 \
                    github.com/blang/semver \
                        lock    v3.5.1 \
                        rmd160  f3746971886e0aa556800bfd543d2f4a89a69767 \
                        sha256  5f5743805f1baf458ddf2dd8f49c553aa1f5c9667feadf357143602489d3587f \
                        size    14842 \
                    github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 \
                        lock    internal/endpoints/v2.7.16 \
                        rmd160  44c4f78b087850028401559761684b9d998b6822 \
                        sha256  93fdae24dd466cd59762a21edf1278d1e4614fdd9f56005ac076c0e84e4a0648 \
                        size    57434177 \
                    cloud.google.com/go/compute/metadata \
                        repo    github.com/googleapis/google-cloud-go \
                        lock    compute/metadata/v0.9.0 \
                        rmd160  b9b22799973c4c72d9b2efe718a22b47644016fd \
                        sha256  5ee4c220bf5020bf72bfb4ffb8951db575c78c9621c0381b84dd34f68e6e650d \
                        size    38793782`

	if out != expected {
		t.Fatalf("unexpected output:\n--- got ---\n%s\n--- want ---\n%s", out, expected)
	}
}

func TestTemplateFromPortfileWithoutGoVendors(t *testing.T) {
	pkg := Package{
		Id:         "github.com/example/app",
		ResolvedId: "github.com/example/app",
		Version:    "v1.2.0",
	}

	tests := []struct {
		name      string
		portfile  string
		goVendors string
		expected  string
	}{
		{
			name: "inserts go.vendors after checksums when dependencies exist",
			portfile: `go.setup            github.com/example/app 1.0.0 v

checksums           rmd160  old \
                    sha256  old \
                    size    100

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`,
			goVendors: "go.vendors          example.com/dep \\\n                        lock    v0.1.0",
			expected: `go.setup            github.com/example/app 1.2.0 v

checksums           new_checksums

go.vendors          example.com/dep \
                        lock    v0.1.0

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`,
		},
		{
			name: "omits go.vendors and extra blank lines when no dependencies exist",
			portfile: `go.setup            github.com/example/app 1.0.0 v

checksums           rmd160  old \
                    sha256  old \
                    size    100

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`,
			goVendors: "",
			expected: `go.setup            github.com/example/app 1.2.0 v

checksums           new_checksums

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`,
		},
		{
			name: "appends go.vendors when neither go.vendors nor checksums exists",
			portfile: `go.setup            github.com/example/app 1.0.0 v
`,
			goVendors: "go.vendors          example.com/dep \\\n                        lock    v0.1.0",
			expected: `go.setup            github.com/example/app 1.2.0 v

go.vendors          example.com/dep \
                        lock    v0.1.0
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmplate, err := templateFromPortfile(pkg, tc.portfile)
			if err != nil {
				t.Fatalf("templateFromPortfile failed: %v", err)
			}
			tplt := template.Must(template.New("portfile").Parse(tmplate))
			var buf bytes.Buffer
			err = tplt.Execute(&buf, map[string]string{
				"Version":   "1.2.0",
				"Checksums": "checksums           new_checksums",
				"GoVendors": tc.goVendors,
			})
			if err != nil {
				t.Fatalf("template execute failed: %v", err)
			}
			if buf.String() != tc.expected {
				t.Fatalf("unexpected output:\n--- got ---\n%s\n--- want ---\n%s", buf.String(), tc.expected)
			}
		})
	}
}

func TestUpdateWithoutGoVendors(t *testing.T) {
	oldPortfile := `# -*- coding: utf-8; mode: tcl; tab-width: 4; indent-tabs-mode: nil; c-basic-offset: 4 -*- vim:fenc=utf-8:ft=tcl:et:sw=4:ts=4:sts=4

PortSystem          1.0
PortGroup           golang 1.0

go.setup            github.com/golang/mod 0.34.0 v
categories
maintainers
license

description

long_description

checksums           rmd160  0000000000000000000000000000000000000000 \
                    sha256  0000000000000000000000000000000000000000000000000000000000000000 \
                    size    12345

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`
	pkg, err := newPackage("github.com/golang/mod", "v0.35.0")
	if err != nil {
		t.Fatalf("newPackage failed: %v", err)
	}
	tmplate, err := templateFromPortfile(pkg, oldPortfile)
	if err != nil {
		t.Fatalf("templateFromPortfile failed: %v", err)
	}
	out, err := generateOne(pkg, tmplate, "")
	if err != nil {
		t.Fatalf("generateOne failed: %v", err)
	}
	expected := `# -*- coding: utf-8; mode: tcl; tab-width: 4; indent-tabs-mode: nil; c-basic-offset: 4 -*- vim:fenc=utf-8:ft=tcl:et:sw=4:ts=4:sts=4

PortSystem          1.0
PortGroup           golang 1.0

go.setup            github.com/golang/mod 0.35.0 v
categories
maintainers
license

description

long_description

checksums           ${distname}${extract.suffix} \
                        rmd160  4f0799514346692c4b4e5d43965cd27b35e31888 \
                        sha256  2267c3c122d5079e51869803d23beae9a80f924637020cbdd5cadafa9b46ec5a \
                        size    126356

go.vendors          golang.org/x/tools \
                        lock    v0.43.0 \
                        rmd160  b377118e8dad709371911d0d4dafc81449b4cfc1 \
                        sha256  8a769c286f139902573535c395226b82e8469cbc4f1a07dcdb1bc728d393e74b \
                        size    8386374

destroot {
    xinstall -m 0755 ${worksrcpath}/${name} ${destroot}${prefix}/bin/
}
`
	if !bytes.Equal(out, []byte(expected)) {
		t.Fatalf("unexpected output:\n--- got ---\n%s\n--- want ---\n%s", out, expected)
	}
}
