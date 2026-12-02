package schedule

import (
	"strings"
	"time"
)

var clusterCheckLocation = time.FixedZone("JST", 9*60*60)

func LocalClusterCheckAt(now time.Time) time.Time {
	local := now.In(clusterCheckLocation)
	return time.Date(local.Year(), local.Month(), local.Day(), 9, 0, 0, 0, clusterCheckLocation)
}

func IsLocalClusterJob(job Job) bool {
	if job.ID == "" || !job.Enabled || job.Err != "" || !job.CheckResult || len(job.CheckScopes) == 0 ||
		job.Daily != "09:00" || job.WeekdayMask != 0 || job.To != "local-codex" || job.Profile != "cluster-read" {
		return false
	}
	for _, scope := range job.CheckScopes {
		name, ok := strings.CutPrefix(scope, "cluster:")
		name, suffix := strings.CutSuffix(name, "/auth")
		if !ok || !suffix || name == "" || strings.ContainsAny(name, "/:") {
			return false
		}
	}
	return true
}

func IsLocalClusterCheck(e Execution) bool {
	return e.Request == "" && !e.Job.Slot.IsZero() && IsLocalClusterJob(e.Job) &&
		e.ID == LocalClusterCheckID(e.Job, e.Job.Slot)
}

func LocalClusterCheckID(job Job, at time.Time) string {
	return requestID(job.OccurrenceName(), at.In(clusterCheckLocation).Format(slotLayout))
}

func localClusterTimes(e Execution, res Result) bool {
	at := LocalClusterCheckAt(res.Started)
	return LocalClusterCheckID(e.Job, at) == e.ID &&
		!res.Started.Before(at) && res.Started.Before(at.Add(15*time.Hour)) &&
		!res.Finished.Before(res.Started) && !res.Finished.After(e.Started.Add(time.Minute))
}
