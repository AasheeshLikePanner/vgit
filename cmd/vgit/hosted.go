package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
)

type hostedRemote struct {
	url            *url.URL
	user, password string
	client         *http.Client
}

func openHostedRemote(address string) (*hostedRemote, error) {
	if !strings.Contains(address, "://") {
		return nil, nil
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("use an HTTPS repository URL without credentials, query, or fragment")
	}
	user, password := os.Getenv("VGIT_REMOTE_USER"), os.Getenv("VGIT_REMOTE_PASSWORD")
	if user == "" || password == "" || strings.Contains(user, ":") {
		return nil, errors.New("set VGIT_REMOTE_USER and VGIT_REMOTE_PASSWORD to your hosted editor credentials")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if ca := os.Getenv("VGIT_REMOTE_CA_CERT"); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, fmt.Errorf("read remote CA certificate: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("load system CA certificates: %w", err)
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("VGIT_REMOTE_CA_CERT contains no PEM certificates")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &hostedRemote{url: u, user: user, password: password, client: &http.Client{
		Transport: transport,
		Timeout:   30 * time.Minute,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func (r *hostedRemote) request(ctx context.Context, method, endpoint string, params url.Values, body io.Reader) (*http.Response, error) {
	u := r.url.JoinPath("api", "sync", "v1", endpoint)
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(r.user, r.password)
	if body != nil {
		req.Header.Set("Content-Type", repo.BundleType)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	defer res.Body.Close()
	var message struct{ Error string }
	if res.Header.Get("Content-Type") == "application/json" {
		json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&message)
	}
	if message.Error != "" {
		return nil, fmt.Errorf("hosted sync %s: %s", res.Status, message.Error)
	}
	return nil, fmt.Errorf("hosted sync: %s", res.Status)
}

func (r *hostedRemote) fetch(ref string) (*repo.Repo, func(), error) {
	ctx := context.Background()
	res, err := r.request(ctx, http.MethodGet, "bundle", url.Values{"ref": {ref}}, nil)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != repo.BundleType {
		return nil, nil, errors.New("the HTTPS endpoint did not return a vgit repository bundle")
	}
	return repo.ReceiveBundle(ctx, res.Body)
}

func (r *hostedRemote) push(source *repo.Repo, from, into string) (store.Hash, error) {
	if err := store.CheckRefName(into); err != nil {
		return "", err
	}
	bundle, err := repo.PrepareBundle(source, from)
	if err != nil {
		return "", err
	}
	defer bundle.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	written := make(chan error, 1)
	go func() {
		err := bundle.Write(ctx, writer)
		writer.CloseWithError(err)
		written <- err
	}()
	res, err := r.request(ctx, http.MethodPost, "push", url.Values{"from": {from}, "into": {into}}, reader)
	reader.Close()
	if writeErr := <-written; err == nil && writeErr != nil {
		res.Body.Close()
		return "", writeErr
	}
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var response struct{ Commit store.Hash }
	if err := json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&response); err != nil {
		return "", err
	}
	if len(response.Commit) != 64 {
		return "", errors.New("hosted server returned an invalid commit ID")
	}
	return response.Commit, nil
}
