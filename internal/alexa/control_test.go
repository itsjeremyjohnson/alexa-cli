package alexa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestEndpointStatesSendsTwentyPerRequestAndStopsWhenThrottled reads 45
// endpoints. The first request of 20 is answered; the second is throttled,
// so the third is never sent and the first 20 states come back with the
// throttle error.
func TestEndpointStatesSendsTwentyPerRequestAndStopsWhenThrottled(t *testing.T) {
	var (
		mu    sync.Mutex
		sizes []int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Variables struct {
				EndpointIDs []string `json:"endpointIds"`
			} `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sizes = append(sizes, len(body.Variables.EndpointIDs))
		n := len(sizes)
		mu.Unlock()
		if n > 1 {
			w.Write([]byte(`{"data":null,"errors":[{"message":"Too many requests"}]}`))
			return
		}
		var eps []string
		for _, id := range body.Variables.EndpointIDs {
			eps = append(eps, fmt.Sprintf(`{"endpointId":%q,"features":[{"name":"power","instance":null,"properties":[{"__typename":"Power","powerStateValue":"ON"}]}]}`, id))
		}
		fmt.Fprintf(w, `{"data":{"listEndpoints":{"endpoints":[%s]}}}`, strings.Join(eps, ","))
	}))
	t.Cleanup(srv.Close)
	ids := make([]string, 45)
	for i := range ids {
		ids[i] = fmt.Sprintf("e%02d", i)
	}
	st, err := fileClient(t, srv.URL).EndpointStates(context.Background(), ids)
	var ge *GraphQLError
	if !errors.As(err, &ge) || !ge.Throttled() {
		t.Fatalf("err = %v, want a throttle error", err)
	}
	if fmt.Sprint(sizes) != "[20 20]" {
		t.Errorf("request sizes = %v, want [20 20]", sizes)
	}
	if len(st.Endpoints) != 20 || st.Endpoints[19].EndpointID != "e19" || st.Endpoints[19].Properties[0].Power != "ON" {
		t.Errorf("states = %+v", st.Endpoints)
	}
}
