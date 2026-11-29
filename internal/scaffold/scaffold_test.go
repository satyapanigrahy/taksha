package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyapanigrahy/taksha"
)

func TestPrepare(t *testing.T) {
	o := Options{Name: "orders-api", Group: "io.satya"}
	if err := o.Prepare(); err != nil {
		t.Fatal(err)
	}
	if o.Package != "io.satya.ordersapi" || o.ClassPrefix != "OrdersApi" || o.Port != 8080 {
		t.Fatalf("unexpected options: %+v", o)
	}
	for _, bad := range []string{"Orders", "a", "-x-", "has_underscore"} {
		if (&Options{Name: bad}).Prepare() == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestRenderSpringBoot(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "orders-api")
	files, err := Render(taksha.Templates, "templates/spring-boot", dest, Options{Name: "orders-api", Group: "io.satya"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"pom.xml",
		"Dockerfile",
		"src/main/java/io/satya/ordersapi/OrdersApiApplication.java",
		"src/test/java/io/satya/ordersapi/OrdersApiApplicationTests.java",
	}
	for _, w := range want {
		if _, err := os.Stat(filepath.Join(dest, w)); err != nil {
			t.Errorf("missing %s (got %v)", w, files)
		}
	}
	pom, _ := os.ReadFile(filepath.Join(dest, "pom.xml"))
	if !strings.Contains(string(pom), "<artifactId>orders-api</artifactId>") {
		t.Errorf("pom.xml not rendered:\n%s", pom)
	}
	if _, err := Render(taksha.Templates, "templates/spring-boot", dest, Options{Name: "orders-api"}); err == nil {
		t.Error("rendering into an existing directory should fail")
	}
}
