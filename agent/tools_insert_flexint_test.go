package agent

import (
	"encoding/json"
	"testing"
)

// Models send status_code as "200" as often as 200. A plain *int rejected the
// whole item and the asset was lost, so the field decodes both.
func TestAssetInputItemStatusCodeLenient(t *testing.T) {
	for _, raw := range []string{
		`{"type":"service","url":"https://a/","status_code":200,"content_length":12}`,
		`{"type":"service","url":"https://a/","status_code":"200","content_length":"12"}`,
	} {
		var item assetInputItem
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if item.StatusCode == nil || *item.StatusCode != 200 {
			t.Fatalf("%s: status_code = %v", raw, item.StatusCode)
		}
		if item.ContentLength == nil || *item.ContentLength != 12 {
			t.Fatalf("%s: content_length = %v", raw, item.ContentLength)
		}
		if got := item.StatusCode.intPtr(); got == nil || *got != 200 {
			t.Fatalf("%s: intPtr = %v", raw, got)
		}
		if got := item.ContentLength.int64Ptr(); got == nil || *got != 12 {
			t.Fatalf("%s: int64Ptr = %v", raw, got)
		}
	}

	var item assetInputItem
	if err := json.Unmarshal([]byte(`{"type":"service","url":"https://a/"}`), &item); err != nil {
		t.Fatal(err)
	}
	if item.StatusCode != nil || item.StatusCode.intPtr() != nil {
		t.Fatal("absent status_code must stay nil")
	}
}
