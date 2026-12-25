// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

// tries is how often one question is put to GitHub: an answer of its
// servers' own trouble (askGitHub's again) is asked for again, since such
// an answer is most often gone with the next request. The backstop's
// reader (gateReader) asks again at once, within its budget of requests;
// fetch waits fetchBackoff first, and twice that before the third try.
const tries = 3

// fetchBackoff is how long fetch waits before it asks GitHub a question a
// second time, and half of how long before the third. The two waits, 3 s,
// are short beside requestTimeout: a fetch that fails leaves its job
// without a map, and the job then runs every test of its module.
const fetchBackoff = time.Second

// askGitHub puts one question to GitHub's REST API once, and returns the
// body of its answer and the URL of the next page its Link header names,
// or "". again says the answer was GitHub's own trouble, which another try
// may not meet: no answer, an answer whose body broke off, or a status of
// 500 and above. Any other status but 200 fails without again, as does
// everything once ctx has ended.
func askGitHub(ctx context.Context, client *http.Client, token secret.Value, target string) (body []byte, next string, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", false, fail.Wrap(err, codeFetch, "build the request")
	}
	req.Header.Set("Authorization", "Bearer "+string(token.Reveal()))
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", ctx.Err() == nil, fail.Wrap(err, codeFetch, "GitHub did not answer")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", resp.StatusCode >= http.StatusInternalServerError, fail.Newf(codeFetch, "GitHub answered %d", resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, "", ctx.Err() == nil, fail.Wrap(err, codeFetch, "GitHub's answer broke off")
	}
	return body, nextLink(resp.Header.Get("Link")), false, nil
}

// askGitHubAgain is askGitHub put up to tries times, after a wait on clk
// of fetchBackoff before the second and twice as long before each after,
// for as long as the answer is GitHub's own trouble. When the last try
// meets it too, the error says how many were made; when ctx ends during a
// wait, the error is of ctx and says what the try before met.
func askGitHubAgain(ctx context.Context, clk clock.Clock, client *http.Client, token secret.Value, target string) ([]byte, string, error) {
	wait := fetchBackoff
	for try := 1; ; try++ {
		body, next, again, err := askGitHub(ctx, client, token, target)
		if !again {
			return body, next, err
		}
		if try == tries {
			return nil, "", fail.Wrap(err, codeFetch, "asked GitHub "+strconv.Itoa(tries)+" times")
		}
		timer := clk.NewTimer(wait)
		select {
		case <-timer.C():
		case <-ctx.Done():
			timer.Stop()
			return nil, "", fail.Wrap(ctx.Err(), codeFetch, "stopped before asking GitHub again, after try "+strconv.Itoa(try)+" of "+strconv.Itoa(tries)+" met \""+err.Error()+"\"")
		}
		wait *= 2
	}
}
