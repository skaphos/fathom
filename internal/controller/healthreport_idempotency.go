/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	fathomv1 "github.com/skaphos/fathom/api/v1"
)

const healthReportNameHashLength = 16

func deterministicHealthReportName(sourceName string, keyParts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(keyParts, "\x00")))
	suffix := hex.EncodeToString(sum[:])[:healthReportNameHashLength]

	const maxNameLength = 253
	maxBaseLength := maxNameLength - len(suffix) - 1
	base := sourceName
	if len(base) > maxBaseLength {
		base = base[:maxBaseLength]
	}
	base = strings.Trim(base, "-.")
	if base == "" {
		base = "healthreport"
	}
	return base + "-" + suffix
}

func useDeterministicHealthReportName(report *fathomv1.HealthReport, sourceName string, keyParts ...string) {
	report.GenerateName = ""
	report.Name = deterministicHealthReportName(sourceName, keyParts...)
}

// createOrReuseHealthReport stores report. What is stored may hold fewer results:
// see boundHealthReport.
func createOrReuseHealthReport(ctx context.Context, c client.Client, recorder events.EventRecorder, check client.Object, report *fathomv1.HealthReport) (*fathomv1.HealthReport, bool, error) {
	report, err := createBoundedHealthReport(ctx, c, recorder, check, report)
	if err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return nil, false, err
		}
		existing := &fathomv1.HealthReport{}
		if getErr := c.Get(ctx, types.NamespacedName{Namespace: report.Namespace, Name: report.Name}, existing); getErr != nil {
			return nil, false, getErr
		}
		if reuseErr := validateReusableHealthReport(existing, report); reuseErr != nil {
			return nil, false, reuseErr
		}
		return existing, false, nil
	}
	return report, true, nil
}

// createBoundedHealthReport creates report within maxHealthReportBytes. If the
// cluster accepts less than that, it tries again with half the bound.
//
// An API server whose HealthReport CRD predates spec.truncation drops that field. A
// log line and an event then say so, once per report.
func createBoundedHealthReport(ctx context.Context, c client.Client, recorder events.EventRecorder, check client.Object, report *fathomv1.HealthReport) (*fathomv1.HealthReport, error) {
	for limit := maxHealthReportBytes; ; limit /= 2 {
		bounded, err := boundHealthReport(report, limit)
		if err != nil {
			return report, err
		}
		note := bounded.Spec.Truncation
		err = c.Create(ctx, bounded)
		if isTooLargeToStore(err) && limit/2 >= minHealthReportBytes {
			continue
		}
		if err != nil || note == nil {
			return bounded, err
		}
		log := logf.FromContext(ctx).WithValues("healthreport", bounded.Name, "limitBytes", limit,
			"observed", note.ObservedChecks, "omitted", note.OmittedChecks, "shortened", note.ShortenedChecks)
		log.Info("HealthReport does not hold every result in full, because they do not fit in one object")
		if bounded.Spec.Truncation == nil {
			log.Error(nil, truncationDroppedMessage)
			recordWarning(recorder, check, eventReasonCRDOutdated, eventActionReconcile, "%s", truncationDroppedMessage)
		}
		return bounded, nil
	}
}

const truncationDroppedMessage = "the HealthReport CRD is older than the operator and must be updated; " +
	"this report does not record that results were left out"

func validateReusableHealthReport(existing, expected *fathomv1.HealthReport) error {
	if existing.Spec.SourceRef != expected.Spec.SourceRef {
		return fmt.Errorf("healthreport %s/%s already exists with mismatched sourceRef", existing.Namespace, existing.Name)
	}
	for key, value := range expected.Labels {
		if existing.Labels[key] != value {
			return fmt.Errorf("healthreport %s/%s already exists with mismatched label %q", existing.Namespace, existing.Name, key)
		}
	}
	if existing.Spec.Result != expected.Spec.Result {
		return fmt.Errorf("healthreport %s/%s already exists with mismatched result", existing.Namespace, existing.Name)
	}
	return nil
}
