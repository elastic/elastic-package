// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package kubectl

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kresource "k8s.io/cli-runtime/pkg/resource"
)

//go:embed kube-state-metrics-single.yaml
var singleDefinitionFile string

//go:embed kube-state-metrics-multiple.yaml
var multipleDefinitionFiles string

func TestExtractResources_singleDefinition(t *testing.T) {
	r, err := extractResources([]byte(singleDefinitionFile))
	require.NoError(t, err)

	assert.Len(t, r, 1)
	assert.Equal(t, "Service", r[0].Kind)
	assert.Equal(t, "kube-state-metrics", r[0].Metadata.Name)
	assert.Equal(t, "kube-system", r[0].Metadata.Namespace)
}

func TestExtractResources_multipleDefinitions(t *testing.T) {
	r, err := extractResources([]byte(multipleDefinitionFiles))
	require.NoError(t, err)

	assert.Len(t, r, 5)
	assert.Equal(t, "ClusterRole", r[1].Kind)
	assert.Equal(t, "kube-state-metrics", r[1].Metadata.Name)
	assert.Empty(t, r[1].Metadata.Namespace)
}

type readyResult struct {
	ready bool
	err   error
}

// fakeReadyChecker returns the given results in order and repeats the last one.
type fakeReadyChecker struct {
	results []readyResult
	calls   int
}

func (c *fakeReadyChecker) IsReady(context.Context, *kresource.Info) (bool, error) {
	result := c.results[min(c.calls, len(c.results)-1)]
	c.calls++
	return result.ready, result.err
}

func TestWaitUntilReady(t *testing.T) {
	resources := kube.ResourceList{{Name: "nginx", Namespace: "default"}}
	serverError := apierrors.NewServiceUnavailable("unavailable")
	notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "nginx")

	t.Run("ready", func(t *testing.T) {
		checker := &fakeReadyChecker{results: []readyResult{{ready: true}}}
		err := waitUntilReady(t.Context(), checker, resources, time.Millisecond, time.Minute)
		require.NoError(t, err)
	})

	t.Run("context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)

		start := time.Now()
		checker := &fakeReadyChecker{results: []readyResult{{ready: false}}}
		err := waitUntilReady(ctx, checker, resources, readinessPollInterval, time.Minute)
		require.ErrorIs(t, err, context.Canceled)
		assert.Less(t, time.Since(start), 5*time.Second)
	})

	t.Run("timeout", func(t *testing.T) {
		checker := &fakeReadyChecker{results: []readyResult{{ready: false}}}
		err := waitUntilReady(t.Context(), checker, resources, time.Millisecond, 100*time.Millisecond)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("retryable error then ready", func(t *testing.T) {
		checker := &fakeReadyChecker{results: []readyResult{{err: serverError}, {err: serverError}, {ready: true}}}
		err := waitUntilReady(t.Context(), checker, resources, time.Millisecond, time.Minute)
		require.NoError(t, err)
		assert.Equal(t, 3, checker.calls)
	})

	t.Run("retryable error until max retries", func(t *testing.T) {
		checker := &fakeReadyChecker{results: []readyResult{{err: serverError}}}
		err := waitUntilReady(t.Context(), checker, resources, time.Millisecond, time.Minute)
		require.ErrorIs(t, err, serverError)
		assert.ErrorContains(t, err, "default/nginx")
		assert.Equal(t, maxReadinessRetries+1, checker.calls)
	})

	t.Run("non-retryable error", func(t *testing.T) {
		checker := &fakeReadyChecker{results: []readyResult{{err: notFound}}}
		err := waitUntilReady(t.Context(), checker, resources, time.Millisecond, time.Minute)
		require.ErrorIs(t, err, notFound)
		assert.ErrorContains(t, err, "default/nginx")
		assert.Equal(t, 1, checker.calls)
	})
}

func TestIsRetryableError(t *testing.T) {
	pods := schema.GroupResource{Resource: "pods"}
	cases := []struct {
		name     string
		err      error
		expected bool
	}{
		{name: "no error", err: nil, expected: false},
		{name: "not an API error", err: errors.New("connection refused"), expected: true},
		{name: "service unavailable", err: apierrors.NewServiceUnavailable("unavailable"), expected: true},
		{name: "too many requests", err: apierrors.NewTooManyRequests("slow down", 1), expected: true},
		{name: "not implemented", err: apierrors.NewGenericServerResponse(http.StatusNotImplemented, "get", pods, "nginx", "", 0, false), expected: false},
		{name: "not found", err: apierrors.NewNotFound(pods, "nginx"), expected: false},
		{name: "forbidden", err: apierrors.NewForbidden(pods, "nginx", errors.New("denied")), expected: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.expected, isRetryableError(c.err))
		})
	}
}
