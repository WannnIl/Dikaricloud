package server_test

import (
	"io"
	"net/http"
	"testing"
)

func TestCopySharedItemsToRecipientDrive(t *testing.T) {
	_, ts := setupTestApp(t)
	owner, recipient := newClient(t), newClient(t)
	api := ts.URL + "/api/v1"
	request := func(client *http.Client, method, route string, payload any, status int) map[string]any {
		t.Helper()
		resp, result := doJSON(t, client, method, api+route, payload, nil)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: got %d, want %d: %v", method, route, resp.StatusCode, status, result)
		}
		return result
	}
	createNode := func(client *http.Client, route string, payload map[string]any) string {
		t.Helper()
		return request(client, http.MethodPost, route, payload, http.StatusCreated)["data"].(map[string]any)["id"].(string)
	}
	request(owner, http.MethodPost, "/auth/login", map[string]string{
		"identifier": "admin", "password": "AdminStrongPass123!",
	}, http.StatusOK)
	request(owner, http.MethodPost, "/admin/users", map[string]any{
		"username": "recipient", "email": "recipient@example.test", "role": "USER", "password": "RecipientPassword123!",
	}, http.StatusCreated)
	request(recipient, http.MethodPost, "/auth/login", map[string]string{
		"identifier": "recipient", "password": "RecipientPassword123!",
	}, http.StatusOK)

	capability := request(recipient, http.MethodGet, "/shared-with-me/copy", nil, http.StatusOK)
	if capability["data"].(map[string]any)["supported"] != true {
		t.Fatal("shared copy availability not advertised")
	}

	shared := createNode(owner, "/nodes/folders", map[string]any{"name": "Family"})
	descendant := createNode(owner, "/nodes/files", map[string]any{"name": "Notes.txt", "content": "Shared text", "parentId": shared})
	private := createNode(owner, "/nodes/files", map[string]any{"name": "Private.txt", "content": "Owner only"})
	destination := createNode(recipient, "/nodes/folders", map[string]any{"name": "My copies"})
	shareID := createNode(owner, "/shares/internal", map[string]any{
		"nodeId": shared, "recipientUsername": "recipient", "permission": "VIEWER",
	})
	copyItems := func(nodeID, folderID string, status int) map[string]any {
		t.Helper()
		return request(recipient, http.MethodPost, "/shared-with-me/copy", map[string]any{
			"items": []map[string]string{{"shareId": shareID, "nodeId": nodeID}}, "targetParentId": folderID, "conflictPolicy": "ask",
		}, status)
	}

	copyItems(private, destination, http.StatusNotFound)
	copyItems(descendant, shared, http.StatusNotFound)
	result := copyItems(shared, destination, http.StatusCreated)
	copiedFolder := result["data"].([]any)[0].(map[string]any)
	copiedID := copiedFolder["id"].(string)
	if copiedID == shared || copiedFolder["parentId"] != destination {
		t.Fatalf("expected a new folder under the recipient's destination: %v", copiedFolder)
	}
	children := request(recipient, http.MethodGet, "/nodes?parentId="+copiedID, nil, http.StatusOK)["data"].(map[string]any)["items"].([]any)
	if len(children) != 1 {
		t.Fatalf("unexpected copied children: %v", children)
	}
	copiedChild := children[0].(map[string]any)["id"].(string)
	if copiedChild == descendant {
		t.Fatal("shared child was moved instead of copied")
	}

	download, err := recipient.Get(api + "/nodes/" + copiedChild + "/download")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(download.Body)
	download.Body.Close()
	if download.StatusCode != http.StatusOK || err != nil || string(body) != "Shared text" {
		t.Fatalf("copied content is wrong: %d %q %v", download.StatusCode, body, err)
	}

	copyItems(shared, destination, http.StatusConflict)
	request(owner, http.MethodDelete, "/shares/internal/"+shareID, nil, http.StatusOK)
	copyItems(descendant, destination, http.StatusNotFound)
	request(owner, http.MethodGet, "/nodes/"+descendant, nil, http.StatusOK)
}
