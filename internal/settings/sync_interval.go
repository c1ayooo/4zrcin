// The automatic check cadence of the two GitHub sources (rules and
// knowledge). Both are minutes: a rule change should reach the nodes in
// minutes, not hours. A file saved before the switch carries interval_hours;
// it is read as hours*60 once and the next save writes interval_minutes only.
package settings

// Defaults and bounds for a source that has never saved an interval.
const (
	DefaultSyncIntervalMinutes = 10
	// MaxSyncIntervalMinutes bounds the interval to 24 hours; a larger value is
	// almost always a typo, and the console's "立即同步" is always available.
	MaxSyncIntervalMinutes = 1440
)

// syncIntervalMinutes resolves the stored interval: interval_minutes when the
// file has one, else the legacy interval_hours converted to minutes. A stored
// interval_minutes of 0 is the operator's explicit "off".
func syncIntervalMinutes(minutes int, legacyHours *int) int {
	if minutes > 0 || legacyHours == nil {
		return minutes
	}
	return *legacyHours * 60
}

// migrateSyncIntervals turns a legacy interval_hours into interval_minutes
// when the settings file is written, so the old field does not linger in a
// saved file. The stored structs are copied, never mutated in place: readers
// hold the old pointers under the store lock.
func (f *File) migrateSyncIntervals() {
	if f.RuleSource != nil && f.RuleSource.LegacyIntervalHours != nil {
		rs := *f.RuleSource
		rs.IntervalMinutes = syncIntervalMinutes(rs.IntervalMinutes, rs.LegacyIntervalHours)
		rs.LegacyIntervalHours = nil
		f.RuleSource = &rs
	}
	if f.KBSource != nil && f.KBSource.LegacyIntervalHours != nil {
		ks := *f.KBSource
		ks.IntervalMinutes = syncIntervalMinutes(ks.IntervalMinutes, ks.LegacyIntervalHours)
		ks.LegacyIntervalHours = nil
		f.KBSource = &ks
	}
}
