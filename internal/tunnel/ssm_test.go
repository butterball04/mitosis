package tunnel

import (
	"reflect"
	"testing"
)

func TestSSMArgsForwardsPrivateBranchPort(t *testing.T) {
	tun := &SSMTunnel{
		LocalHost:  "127.0.0.1",
		LocalPort:  13306,
		RemoteHost: "127.0.0.1",
		RemotePort: 4001,
		InstanceID: "i-0123456789abcdef0",
		Region:     "us-east-1",
		Profile:    "engineering",
	}

	want := []string{
		"ssm", "start-session",
		"--target", "i-0123456789abcdef0",
		"--document-name", "AWS-StartPortForwardingSessionToRemoteHost",
		"--parameters", "host=127.0.0.1,portNumber=4001,localPortNumber=13306",
		"--region", "us-east-1",
		"--profile", "engineering",
	}
	if got := tun.AWSArgs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("AWSArgs() = %#v, want %#v", got, want)
	}
}
