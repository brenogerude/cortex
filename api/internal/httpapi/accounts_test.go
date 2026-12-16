package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"cortex/api/internal/accounts"
	"cortex/api/internal/auth"
	"cortex/api/internal/persist"
	"cortex/api/internal/store"
)

func TestAccountsRoutes(t *testing.T) {
	testCases := []struct {
		name, method, path, body string
		code                     int
		want                     string
	}{
		{"GIVEN the page: WHEN read -> THEN 200 with the accounts", "GET", "/api/accounts", "", 200, `"accounts":{"users":[{"name":"root"`},
		{"GIVEN a new account: WHEN posted -> THEN 200", "POST", "/api/accounts/users", `{"name":"carl","shell":"/bin/bash","password":"long enough","ssh":"off"}`, 200, `"name":"carl"`},
		{"GIVEN a bad name: WHEN posted -> THEN 400 with the accounts", "POST", "/api/accounts/users", `{"name":"A B","shell":"/bin/bash"}`, 400, `"accounts":{`},
		{"GIVEN an edit: WHEN put -> THEN 200", "PUT", "/api/accounts/users/bob", `{"fullName":"Robert"}`, 200, `"fullName":"Robert"`},
		{"GIVEN root: WHEN deleted -> THEN 403", "DELETE", "/api/accounts/users/root", "", 403, "root always keeps"},
		{"GIVEN nobody: WHEN deleted -> THEN 404", "DELETE", "/api/accounts/users/zed", "", 404, "no such account"},
		{"GIVEN bob: WHEN deleted with his home -> THEN 200", "DELETE", "/api/accounts/users/bob?home=1", "", 200, `"users"`},
		{"GIVEN a password: WHEN put -> THEN 200 and it is not in the answer", "PUT", "/api/accounts/users/bob/password", `{"password":"s3cret-value"}`, 200, `"users"`},
		{"GIVEN a broken body: WHEN put -> THEN 400 without quoting it", "PUT", "/api/accounts/users/bob/password", `{"password":"s3cret-value`, 400, "invalid body"},
		{"GIVEN bob: WHEN his password is locked -> THEN 200", "PUT", "/api/accounts/users/bob/lock", `{"locked":true}`, 200, `"password":"locked"`},
		{"GIVEN bob: WHEN SSH is taken away -> THEN it waits for Keep", "PUT", "/api/accounts/users/bob/ssh", `{"access":"off"}`, 200, `"pending":{`},
		{"GIVEN nothing waiting: WHEN kept -> THEN 400", "POST", "/api/accounts/ssh/confirm", "", 400, "already went back"},
		{"GIVEN nothing waiting: WHEN reverted -> THEN 400", "POST", "/api/accounts/ssh/revert", "", 400, "already went back"},
		{"GIVEN a private key: WHEN posted -> THEN 400", "POST", "/api/accounts/users/bob/keys", `{"keys":"-----BEGIN OPENSSH PRIVATE KEY-----"}`, 400, "private key"},
		{"GIVEN an unknown key: WHEN deleted -> THEN 404", "DELETE", "/api/accounts/users/bob/keys?fingerprint=SHA256%3Ax", "", 404, "no such key"},
		{"GIVEN Samba: WHEN access is given -> THEN 200", "PUT", "/api/accounts/users/ana/samba", `{"password":"s3cret-value","new":true}`, 200, `"samba":true`},
		{"GIVEN a wrong password: WHEN put -> THEN 400, not a removal", "PUT", "/api/accounts/users/bob/samba", `{}`, 400, "not the password"},
		{"GIVEN bob on Samba: WHEN taken away -> THEN 200", "DELETE", "/api/accounts/users/bob/samba", "", 200, `"users"`},
		{"GIVEN a new group: WHEN posted -> THEN 200", "POST", "/api/accounts/groups", `{"name":"photos","members":["bob"]}`, 200, `"name":"photos"`},
		{"GIVEN a group: WHEN its members are put -> THEN 200", "PUT", "/api/accounts/groups/media", `{"members":["ana"]}`, 200, `"members":["ana"]`},
		{"GIVEN a package's group: WHEN deleted -> THEN 403", "DELETE", "/api/accounts/groups/docker", "", 403, "belongs to a package"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := persist.New(filepath.Join(t.TempDir(), "data"), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), ps, fstest.MapFS{}, WithAccounts(accounts.New(accounts.NewFake().Deps()))))
			defer srv.Close()
			req, _ := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.code || !strings.Contains(string(b), tc.want) {
				t.Fatalf("%d %s", res.StatusCode, b)
			}
			if strings.Contains(string(b), "s3cret") {
				t.Fatal("the answer holds the password")
			}
		})
	}
}
