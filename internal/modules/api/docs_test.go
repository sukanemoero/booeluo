package api

import (
	"strings"
	"testing"
)

func TestEmbeddedDocumentationAccess(t *testing.T) {
	for _, path := range []string{"/docs/", "/docs/swagger-ui-bundle.js", "/openapi.yaml"} {
		h := newHarness(t,nil)
		if rec:=h.do("GET",path,adminToken,"",nil);rec.Code!=404{t.Fatalf("disabled %s: %d",path,rec.Code)}
	}
	h:=newS7a(t,func(o *Options){sessionOpts(o);o.Session.AllowAdmin=true;o.Docs.Enabled=true},nil)
	for _,path:=range []string{"/docs/","/docs/swagger-ui.css","/openapi.yaml"}{
		if rec:=h.do("GET",path,clientToken,"",nil);rec.Code!=403{t.Fatalf("client %s: %d",path,rec.Code)}
		if rec:=h.do("GET",path,"","",nil);rec.Code!=401{t.Fatalf("anonymous %s: %d",path,rec.Code)}
	}
	c,_:=h.login(adminToken)
	rec:=h.withCookie("GET","/openapi.yaml",c,"",nil)
	if rec.Code!=200||!strings.HasPrefix(rec.Body.String(),"openapi: 3.1.0"){t.Fatalf("spec: %d",rec.Code)}
	rec=h.withCookie("GET","/docs/config.js",c,"",nil)
	if rec.Code!=200||!strings.Contains(rec.Body.String(),"= false"){t.Fatalf("interactive default: %d",rec.Code)}
}
