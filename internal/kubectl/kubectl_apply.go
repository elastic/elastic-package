// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package kubectl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	kresource "k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/rest"

	"github.com/elastic/elastic-package/internal/logger"
)

const (
	readinessTimeout = 10 * time.Minute

	// readinessPollInterval and maxReadinessRetries are the values used by the
	// Helm waiter.
	readinessPollInterval = 2 * time.Second
	maxReadinessRetries   = 30
)

type resource struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   metadata `yaml:"metadata"`
	Status     *status  `yaml:"status"`

	Items []resource `yaml:"items"`
}

func (r resource) String() string {
	return fmt.Sprintf("%s (kind: %s, namespace: %s)", r.Metadata.Name, r.Kind, r.Metadata.Namespace)
}

type metadata struct {
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
}

type status struct {
	Conditions *[]condition
}

//lint:ignore U1000 unused, but let's keep it by now.
func (s status) isReady() (*condition, bool) {
	if s.Conditions == nil {
		return nil, false // safe fallback
	}

	for _, c := range *s.Conditions {
		if (c.Type == "Ready" || c.Type == "Available") && !strings.Contains(c.Message, "does not have minimum availability") {
			return &c, true
		}
	}
	return nil, false
}

type condition struct {
	LastUpdateTime time.Time `yaml:"lastUpdateTime"`
	Message        string    `yaml:"message"`
	Type           string    `yaml:"type"`
}

func (c condition) String() string {
	return fmt.Sprintf("%s (type: %s, time: %v)", c.Message, c.Type, c.LastUpdateTime)
}

// Apply function adds resources to the Kubernetes cluster based on provided definitions.
func Apply(ctx context.Context, definitionsPath []string) error {
	logger.Debugf("Apply Kubernetes custom definitions")
	out, err := modifyKubernetesResources(ctx, "apply", definitionsPath)
	if err != nil {
		return fmt.Errorf("can't modify Kubernetes resources (apply): %w", err)
	}

	logger.Debugf("Handle \"apply\" command output")
	err = handleApplyCommandOutput(ctx, out)
	if err != nil {
		return fmt.Errorf("can't handle command output: %w", err)
	}
	return nil
}

// ApplyStdin function adds resources to the Kubernetes cluster based on provided stdin.
func ApplyStdin(ctx context.Context, input []byte) error {
	logger.Debugf("Apply Kubernetes stdin")
	out, err := applyKubernetesResourcesStdin(ctx, input)
	if err != nil {
		return fmt.Errorf("can't modify Kubernetes resources (apply stdin): %w", err)
	}

	logger.Debugf("Handle \"apply\" command output")
	err = handleApplyCommandOutput(ctx, out)
	if err != nil {
		return fmt.Errorf("can't handle command output: %w", err)
	}
	return nil
}

func handleApplyCommandOutput(ctx context.Context, out []byte) error {
	logger.Debugf("Extract resources from command output")
	resources, err := extractResources(out)
	if err != nil {
		return fmt.Errorf("can't extract resources: %w", err)
	}

	logger.Debugf("Wait for ready resources")
	err = waitForReadyResources(ctx, resources)
	if err != nil {
		return fmt.Errorf("resources are not ready: %w", err)
	}
	return nil
}

// readyChecker reports whether a Kubernetes resource is ready. It is implemented
// by the Helm kube.ReadyChecker.
type readyChecker interface {
	IsReady(ctx context.Context, info *kresource.Info) (bool, error)
}

func waitForReadyResources(ctx context.Context, resources []resource) error {
	var resList kube.ResourceList
	for _, r := range resources {
		resInfo, err := createResourceInfo(r)
		if err != nil {
			return fmt.Errorf("can't fetch resource info: %w", err)
		}
		resList = append(resList, resInfo)
	}

	clientSet, err := kube.New(nil).Factory.KubernetesClientSet()
	if err != nil {
		return fmt.Errorf("can't create Kubernetes client: %w", err)
	}
	// In case of elastic-agent daemonset the wait will not work as expected
	// because in single node clusters one pod of the daemonset can always
	// be unavailable (DaemonSet.spec.updateStrategy.rollingUpdate.maxUnavailable defaults to 1).
	// daemonSetReady will return true regardless of the pod not being ready yet.
	// Can be solved with multi-node clusters.
	checker := kube.NewReadyChecker(clientSet, logger.Debugf, kube.PausedAsReady(true))
	err = waitUntilReady(ctx, &checker, resList, readinessPollInterval, readinessTimeout)
	if err != nil {
		return fmt.Errorf("waiter failed: %w", err)
	}
	return nil
}

// waitUntilReady polls the resources until all of them are ready, the timeout
// expires or ctx is canceled. It follows the waiter behind kube.Client.Wait,
// which doesn't support cancelation: retryable errors are retried up to
// maxReadinessRetries times in a row for each resource.
func waitUntilReady(ctx context.Context, checker readyChecker, resources kube.ResourceList, interval, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	numberOfErrors := make([]int, len(resources))
	return wait.PollUntilContextCancel(ctx, interval, true, func(ctx context.Context) (bool, error) {
		for i, info := range resources {
			ready, err := checker.IsReady(ctx, info)
			if isRetryableError(err) {
				numberOfErrors[i]++
				if numberOfErrors[i] > maxReadinessRetries {
					return false, fmt.Errorf("can't check readiness of %s/%s after %d retries: %w", info.Namespace, info.Name, maxReadinessRetries, err)
				}
				logger.Debugf("Retrying readiness check of %s/%s (%d/%d): %v", info.Namespace, info.Name, numberOfErrors[i], maxReadinessRetries, err)
				return false, nil
			}
			numberOfErrors[i] = 0
			if err != nil {
				return false, fmt.Errorf("can't check readiness of %s/%s: %w", info.Namespace, info.Name, err)
			}
			if !ready {
				return false, nil
			}
		}
		return true, nil
	})
}

// isRetryableError reports whether err may be temporary, with the same rules as
// the Helm waiter: errors that are not API errors, rate limiting and server
// errors other than 501 are retried.
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	var statusErr *apierrors.StatusError
	if !errors.As(err, &statusErr) {
		return true
	}
	code := statusErr.Status().Code
	return code == 0 || code == http.StatusTooManyRequests || (code >= 500 && code != http.StatusNotImplemented)
}

func extractResources(output []byte) ([]resource, error) {
	r, err := extractResource(output)
	if err != nil {
		return nil, err
	}

	if len(r.Items) == 0 {
		return []resource{*r}, nil
	}
	return r.Items, nil
}

func extractResource(output []byte) (*resource, error) {
	var r resource
	err := yaml.Unmarshal(output, &r)
	if err != nil {
		return nil, fmt.Errorf("can't unmarshal command output: %w", err)
	}
	return &r, nil
}

func createResourceInfo(r resource) (*kresource.Info, error) {
	scope := meta.RESTScopeNamespace
	if r.Metadata.Namespace == "" {
		scope = meta.RESTScopeRoot
	}

	restClient, err := createRESTClientForResource(r)
	if err != nil {
		return nil, fmt.Errorf("can't create REST client for resource: %w", err)
	}

	var group string
	var version string

	if g, v, ok := strings.Cut(r.APIVersion, "/"); ok {
		group = g
		version = v
	} else {
		version = r.APIVersion
	}

	resInfo := &kresource.Info{
		Name:      r.Metadata.Name,
		Namespace: r.Metadata.Namespace,
		Mapping: &meta.RESTMapping{
			GroupVersionKind: schema.GroupVersionKind{
				Group:   group,
				Version: version,
				Kind:    strings.ToLower(r.Kind),
			},
			Resource: schema.GroupVersionResource{
				Group:    group,
				Version:  version,
				Resource: r.Kind + "s"}, // "s" is for plural
			Scope: scope,
		},
		Client: restClient,
	}

	logger.Debugf("Sync resource info: %s (kind: %s, namespace: %s)", r.Metadata.Name, r.Kind, r.Metadata.Namespace)
	err = resInfo.Get()
	if err != nil {
		return nil, fmt.Errorf("can't sync resource info: %w", err)
	}
	return resInfo, nil
}

func createRESTClientForResource(r resource) (*rest.RESTClient, error) {
	restClientGetter := genericclioptions.NewConfigFlags(true)
	restConfig, err := restClientGetter.ToRESTConfig()
	if err != nil {
		return nil, fmt.Errorf("can't convert to REST config: %w", err)
	}
	restConfig.NegotiatedSerializer = kresource.UnstructuredPlusDefaultContentConfig().NegotiatedSerializer

	if !strings.Contains(r.APIVersion, "/") {
		restConfig.APIPath = "/api/" + r.APIVersion
	} else {
		restConfig.APIPath = "/apis/" + r.APIVersion
	}

	restClient, err := rest.UnversionedRESTClientFor(restConfig)
	if err != nil {
		return nil, fmt.Errorf("can't create unversioned REST client: %w", err)
	}
	return restClient, nil
}
