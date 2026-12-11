// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package stack

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strings"

	"github.com/elastic/go-resource"

	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/profile"
)

const (
	hostPortsFixed  = "fixed"
	hostPortsRandom = "random"

	// hostAddress is the address of the host where the ports of the stack are published.
	hostAddress = "127.0.0.1"

	// Names of the host ports of the stack.
	hostPortElasticsearch          = "elasticsearch"
	hostPortKibana                 = "kibana"
	hostPortPackageRegistry        = "package_registry"
	hostPortPackageRegistryMetrics = "package_registry_metrics"
	hostPortFleetServer            = "fleet_server"
	hostPortAPMServer              = "apm_server"
	hostPortLogstash               = "logstash"
	hostPortLogstashAPI            = "logstash_api"
)

// publishedPorts are the ports that the compose file of the stack publishes on the host,
// with the names that identify their host ports, and the services that publish them.
var publishedPorts = []struct{ name, service, port string }{
	{hostPortElasticsearch, "elasticsearch", "9200"},
	{hostPortKibana, "kibana", "5601"},
	{hostPortPackageRegistry, "package-registry", "8080"},
	{hostPortPackageRegistryMetrics, "package-registry", "9000"},
	{hostPortFleetServer, "fleet-server", "8220"},
	{hostPortAPMServer, "fleet-server", "8200"},
	{hostPortLogstash, "logstash", "5044"},
	{hostPortLogstashAPI, "logstash", "9600"},
}

// hostPortKey returns the name of the template fact, and of the config parameter, with the
// host port where a port of the stack is published.
func hostPortKey(name string) string {
	return "host_port_" + name
}

// hostPort returns the port of the host where a port of the stack is published. It is the
// default port, unless the config has another one.
func hostPort(config Config, name string) string {
	if port := config.Parameters[hostPortKey(name)]; port != "" {
		return port
	}
	for _, published := range publishedPorts {
		if published.name == name {
			return published.port
		}
	}
	return ""
}

// publishedAddress returns the address of the host where a port of the stack is published.
func publishedAddress(config Config, name string) string {
	return net.JoinHostPort(hostAddress, hostPort(config, name))
}

// usesRandomHostPorts reports whether some port of the stack with this config is published
// on a random host port.
func usesRandomHostPorts(config Config) bool {
	for _, published := range publishedPorts {
		if config.Parameters[hostPortKey(published.name)] != "" {
			return true
		}
	}
	return false
}

// checkHostPortsChosen returns an error if the profile is set to use random host ports and
// its stack has never been started. The addresses of the stack are not known in that case.
func checkHostPortsChosen(profile *profile.Profile) error {
	if profile.Config(configHostPorts, hostPortsFixed) != hostPortsRandom {
		return nil
	}
	_, err := os.Stat(configPath(profile))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the stack of profile %q uses random host ports and has not been started, start it with 'elastic-package stack up' to choose them", profile.ProfileName)
	}
	if err != nil {
		return fmt.Errorf("failed to check stack config: %w", err)
	}
	return nil
}

// setHostPorts applies the host ports setting of the profile to the config of a stack that
// is about to start.
func setHostPorts(options Options, config Config) (Config, error) {
	setting := options.Profile.Config(configHostPorts, hostPortsFixed)
	if setting != hostPortsFixed && setting != hostPortsRandom {
		return Config{}, fmt.Errorf("unsupported value %q for %s, supported values: %s, %s", setting, configHostPorts, hostPortsFixed, hostPortsRandom)
	}
	random := setting == hostPortsRandom

	previous, err := LoadConfig(options.Profile)
	if err != nil {
		return Config{}, fmt.Errorf("failed to load previous stack config: %w", err)
	}
	if !random && !usesRandomHostPorts(previous) {
		return config, nil
	}

	services, err := dockerComposeStatus(options)
	if err != nil {
		return Config{}, fmt.Errorf("failed to check status of stack services: %w", err)
	}
	current := make(map[string]string)
	for _, service := range services {
		for _, published := range publishedPorts {
			if published.service == service.Name {
				current[hostPortKey(published.name)] = service.hostPorts[published.port]
			}
		}
	}
	// Only the services that are started can change their ports.
	started := withDependentServices(options.Services)
	isStarted := func(service string) bool {
		return len(started) == 0 || slices.Contains(started, service)
	}

	config.Parameters, err = chooseHostPorts(random, previous.Parameters, current, isStarted)
	if err != nil {
		return Config{}, err
	}
	config.ElasticsearchHost = "https://" + publishedAddress(config, hostPortElasticsearch)
	config.KibanaHost = "https://" + publishedAddress(config, hostPortKibana)

	var kept []string
	for _, published := range publishedPorts {
		isRandom := hostPort(config, published.name) != published.port
		if isRandom != random && !slices.Contains(kept, published.service) {
			kept = append(kept, published.service)
		}
	}
	if len(kept) > 0 {
		logger.Warnf("Services that are not started again keep their host ports (%s), run 'elastic-package stack up' without --services to apply the %s setting to them", strings.Join(kept, ", "), configHostPorts)
	}
	return config, nil
}

// chooseHostPorts returns the config parameters with the host ports to use for a stack.
// Only the ports that are not the default ones are included.
//
// A port of a running service is kept, unless the service is started again and the port
// doesn't follow the setting, random or fixed. Any other port follows the setting. A random
// port is the previous one if it is still free, so the address doesn't change when the
// stack is started again.
//
// Ports are given by their keys: the previous ones are the parameters of the previous
// config, and the current ones are the ports where running services are published.
func chooseHostPorts(random bool, previous, current map[string]string, isStarted func(service string) bool) (map[string]string, error) {
	ports := make(map[string]string)
	for _, published := range publishedPorts {
		key := hostPortKey(published.name)
		port := current[key]
		follows := (port != published.port) == random
		if port == "" || (isStarted(published.service) && !follows) {
			port = published.port
			if random {
				listener, err := listenHostPort(previous[key])
				if err != nil {
					return nil, fmt.Errorf("failed to find a free port on the host for %s: %w", published.service, err)
				}
				// Keep the port in use until all of them are chosen, so they are different.
				defer listener.Close()

				_, port, err = net.SplitHostPort(listener.Addr().String())
				if err != nil {
					return nil, fmt.Errorf("failed to read the port chosen for %s: %w", published.service, err)
				}
			}
		}
		if port != published.port {
			ports[key] = port
		}
	}
	return ports, nil
}

// listenHostPort listens on the preferred port of the host if it is free, or on a random
// free port otherwise.
func listenHostPort(preferred string) (net.Listener, error) {
	if preferred != "" {
		listener, err := net.Listen("tcp", net.JoinHostPort(hostAddress, preferred))
		if err == nil {
			return listener, nil
		}
		logger.Debugf("Host port %s is not available anymore, a new one will be used: %v", preferred, err)
	}
	return net.Listen("tcp", net.JoinHostPort(hostAddress, "0"))
}

// hostPortFacts returns the facts used to publish the ports of the stack in the compose file.
func hostPortFacts(config Config) resource.StaticFacter {
	facts := make(resource.StaticFacter)
	for _, published := range publishedPorts {
		facts[hostPortKey(published.name)] = hostPort(config, published.name)
	}
	return facts
}

// retryWithNewHostPorts starts the stack again if some of its host ports had to be
// replaced after a failed start. Otherwise it returns the error of the failed start.
func retryWithNewHostPorts(ctx context.Context, options Options, agentVersion string, config Config, startErr error) error {
	retryConfig, err := setHostPorts(options, config)
	if err != nil {
		return errors.Join(startErr, fmt.Errorf("choosing host ports again failed: %w", err))
	}
	if maps.Equal(retryConfig.Parameters, config.Parameters) {
		return startErr
	}

	options.Printer.Println("Some host ports are not free anymore, trying again with new ones.")
	printUserConfig(options.Printer, retryConfig)
	printKibanaBrowserURL(options.Printer, options.Profile, retryConfig)

	err = applyResources(options.Profile, options.AppConfig, options.StackVersion, agentVersion, retryConfig)
	if err != nil {
		return fmt.Errorf("creating stack files failed: %w", err)
	}
	err = storeConfig(options.Profile, retryConfig)
	if err != nil {
		return fmt.Errorf("failed to store config: %w", err)
	}
	return dockerComposeUp(ctx, options)
}

// mainPorts are the names of the ports that are in the URLs of the services.
var mainPorts = map[string]string{
	"elasticsearch":    hostPortElasticsearch,
	"kibana":           hostPortKibana,
	"package-registry": hostPortPackageRegistry,
	"fleet-server":     hostPortFleetServer,
	"logstash":         hostPortLogstash,
}

// setURLs sets the URLs of the services, if some port of the stack is published on a random
// host port. They are built with the host ports where the services are published now.
func setURLs(services []ServiceStatus, profile *profile.Profile) {
	random := false
	for _, service := range services {
		for _, published := range publishedPorts {
			port := service.hostPorts[published.port]
			if published.service == service.Name && port != "" && port != published.port {
				random = true
			}
		}
	}
	if !random {
		return
	}

	for i, service := range services {
		for _, published := range publishedPorts {
			port := service.hostPorts[published.port]
			if published.service != service.Name || published.name != mainPorts[service.Name] || port == "" {
				continue
			}
			switch service.Name {
			case "kibana":
				services[i].URL = kibanaBrowserURL(profile, port)
			case "logstash":
				// The input for Elastic Agent doesn't use HTTP.
				services[i].URL = net.JoinHostPort(hostAddress, port)
			default:
				services[i].URL = "https://" + net.JoinHostPort(hostAddress, port)
			}
		}
	}
}

// kibanaBrowserURL returns the address of Kibana to use in browsers, for a stack that uses
// random host ports.
func kibanaBrowserURL(profile *profile.Profile, port string) string {
	// Browsers share cookies between the ports of a host, so each profile gets its own
	// hostname to keep the sessions of different stacks apart. Browsers resolve any name
	// under localhost to the loopback address.
	return "https://" + net.JoinHostPort(profile.ProfileName+".localhost", port)
}

// printKibanaBrowserURL prints the address of Kibana to use in browsers, if the stack uses
// random host ports.
func printKibanaBrowserURL(printer Printer, profile *profile.Profile, config Config) {
	if printer == nil || !usesRandomHostPorts(config) {
		return
	}
	printer.Printf("Kibana URL for browsers: %s\n", kibanaBrowserURL(profile, hostPort(config, hostPortKibana)))
}
