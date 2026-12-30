/*
Copyright 2026 The Cockroach Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Command cleanup deletes the namespaces the e2e tests create and waits until their persistent volumes are deleted.
// Run it before deleting a cluster, which doesn't delete the volumes' cloud disks.
package main

import (
	"context"
	"flag"
	"log"
	"time"

	testenv "github.com/cockroachdb/cockroach-operator/pkg/testutil/env"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
)

func main() {
	timeout := flag.Duration("timeout", 15*time.Minute, "how long to wait for the namespaces and volumes to be deleted")
	flag.Parse()

	if err := run(*timeout); err != nil {
		log.Fatal(err)
	}
	log.Print("deleted the e2e test namespaces and their persistent volumes")
}

func run(timeout time.Duration) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return testenv.DeleteSandboxNamespaces(ctx, clientset, 10*time.Second, log.Printf)
}
