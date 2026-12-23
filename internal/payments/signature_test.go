package payments

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// The test vector of ARCHITECTURE section 9.
const (
	vectorSecret = "whsec_aiopen_r2_test"
	vectorHeader = "t=1700000000,v1=af1e9a103aaecca2c6f22e35b3ef60bc020b9dd3dbb4607e07de5c0fe2a598e6"
	vectorBody   = `{"id":"evt_1"}`
)

var vectorTime = time.Unix(1700000000, 0)

func TestVector(t *testing.T) {
	if got := sign([]byte(vectorSecret), vectorTime, []byte(vectorBody)); got != vectorHeader {
		t.Errorf("sign: got %s, want %s", got, vectorHeader)
	}
	if err := verify([]byte(vectorSecret), vectorHeader, []byte(vectorBody), vectorTime); err != nil {
		t.Errorf("verify: %v", err)
	}
}

func TestVerify(t *testing.T) {
	good := strings.TrimPrefix(vectorHeader, "t=1700000000,")
	zeros := "v1=" + strings.Repeat("0", 64)
	tests := []struct {
		name, secret, header, body string
		now                        time.Time
		want                       error
	}{
		{"second v1 matches", vectorSecret, "t=1700000000," + zeros + "," + good, vectorBody, vectorTime, nil},
		{"spaces after commas", vectorSecret, "t=1700000000, " + good, vectorBody, vectorTime, nil},
		{"exactly 5 minutes old", vectorSecret, vectorHeader, vectorBody, vectorTime.Add(5 * time.Minute), nil},
		{"over 5 minutes old", vectorSecret, vectorHeader, vectorBody, vectorTime.Add(5*time.Minute + time.Second), errTimestamp},
		{"over 5 minutes ahead", vectorSecret, vectorHeader, vectorBody, vectorTime.Add(-5*time.Minute - time.Second), errTimestamp},
		{"another secret", "whsec_other", vectorHeader, vectorBody, vectorTime, errSignature},
		{"secret without its prefix", "aiopen_r2_test", vectorHeader, vectorBody, vectorTime, errSignature},
		{"changed body", vectorSecret, vectorHeader, `{"id":"evt_2"}`, vectorTime, errSignature},
		{"changed timestamp", vectorSecret, "t=1700000001," + good, vectorBody, vectorTime, errSignature},
		{"no header", vectorSecret, "", vectorBody, vectorTime, errSignature},
		{"no v1", vectorSecret, "t=1700000000", vectorBody, vectorTime, errSignature},
		{"no t", vectorSecret, good, vectorBody, vectorTime, errSignature},
		{"v1 cut short", vectorSecret, vectorHeader[:len(vectorHeader)-2], vectorBody, vectorTime, errSignature},
		{"v1 is not hex", vectorSecret, "t=1700000000,v1=zz", vectorBody, vectorTime, errSignature},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := verify([]byte(tt.secret), tt.header, []byte(tt.body), tt.now); !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
}
