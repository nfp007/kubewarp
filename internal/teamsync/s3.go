// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/tools"
)

var (
	bucketRE  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,254}$`)
	profileRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9 _.@/+=:,-]*$`)
)

func checkS3(src config.Source) error {
	bucket, _, _ := strings.Cut(strings.TrimPrefix(src.From, "s3://"), "/")
	if !bucketRE.MatchString(bucket) {
		return errors.New("invalid bucket name; the address is like s3://bucket/path/clusters.yaml")
	}
	if src.Profile != "" && !profileRE.MatchString(src.Profile) {
		return errors.New("invalid name of an AWS profile")
	}
	if src.Endpoint == "" {
		return nil
	}
	u, err := url.Parse(src.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsFunc(src.Endpoint, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("invalid endpoint; it is like https://s3.example.com")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && !ip.IsLoopback()) {
		return errors.New("the endpoint must be an https address, or others in the network could change the list")
	}
	return nil
}

// s3Object is the address of the list: FileName in the bucket or below a prefix with / at
// the end.
func s3Object(from string) string {
	if rest := strings.TrimPrefix(from, "s3://"); !strings.Contains(rest, "/") {
		return from + "/" + FileName
	}
	if strings.HasSuffix(from, "/") {
		return from + FileName
	}
	return from
}

// s3 reads with the user's AWS CLI, which has the login, SSO and proxy settings.
func (a Access) s3(ctx context.Context, src config.Source) ([]byte, error) {
	var args []string
	if src.Profile != "" {
		args = append(args, "--profile="+src.Profile)
	}
	if src.Endpoint != "" {
		args = append(args, "--endpoint-url="+src.Endpoint)
	}
	return a.run(ctx, program{
		name: tools.AWS, what: "a list in S3", max: profile.MaxSize,
		args: append(args, "s3", "cp", "--only-show-errors", s3Object(src.From), "-"),
		env:  []string{"AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off"},
	})
}
