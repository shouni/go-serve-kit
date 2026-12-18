package staticfiles_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/shouni/go-serve-kit/staticfiles"
)

// In practice FS is an embed.FS from //go:embed; fstest.MapFS stands in for it here.
func ExampleNew() {
	assets := fstest.MapFS{
		"static/css/app.css":                          {Data: []byte("body{}")},
		"static/vendor/bootstrap-5.3.8/bootstrap.css": {Data: []byte(".btn{}")},
	}

	files, err := staticfiles.New(staticfiles.Config{FS: assets, Dir: "static"})
	if err != nil {
		fmt.Println(err) // a wrong Dir stops here
		return
	}
	mux := http.NewServeMux()
	mux.Handle("/static/", files)

	for _, target := range []string{"/static/css/app.css", "/static/vendor/bootstrap-5.3.8/bootstrap.css", "/static/css/"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		fmt.Printf("%s -> %d %q\n", target, rec.Code, rec.Header().Get("Cache-Control"))
	}
	// Output:
	// /static/css/app.css -> 200 "public, max-age=300, must-revalidate"
	// /static/vendor/bootstrap-5.3.8/bootstrap.css -> 200 "public, max-age=31536000, immutable"
	// /static/css/ -> 404 ""
}

// DisableETag is for an FS whose contents can change after startup (os.DirFS during
// development): the ETag is computed once, so it would go stale.
func ExampleNew_disableETag() {
	assets := fstest.MapFS{"static/css/app.css": {Data: []byte("body{}")}}

	files, err := staticfiles.New(staticfiles.Config{FS: assets, Dir: "static", DisableETag: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	rec := httptest.NewRecorder()
	files.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/css/app.css", nil))
	fmt.Printf("%d etag=%q\n", rec.Code, rec.Header().Get("ETag"))
	// Output:
	// 200 etag=""
}
