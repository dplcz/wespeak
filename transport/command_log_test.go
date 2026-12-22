package transport

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestDebugPacketsOmitsKeysAndServerEchoes(t *testing.T) {
	var out bytes.Buffer
	c := &Client{
		cfg:       Config{DebugPackets: true, Logger: log.New(&out, "", 0)},
		connected: true,
	}
	for _, raw := range []string{
		"notifytokenused token=SECRET clid=42",
		"notifytokenlist token_type=1|token=SECRET",
		"notifyclientinfo clid=2 client_default_token=SECRET",
		"notifystartupload ftkey=SECRET",
		"notifystartdownload ftkey=SECRET",
		"notifystatusfiletransfer status=2 msg=SECRET",
		"error id=3840 msg=SECRET extra_msg=SECRET",
		"notifyserveredited virtualserver_name=Example",
	} {
		c.dispatchCommand(raw, false)
	}
	got := out.String()
	if strings.Contains(got, "SECRET") {
		t.Fatal("debug logger exposed a privilege key or transfer key")
	}
	for _, want := range []string{"notifytokenused", "error id=3840", "notifystatusfiletransfer status=2", "virtualserver_name=Example"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing diagnostic information %q", want)
		}
	}
}
