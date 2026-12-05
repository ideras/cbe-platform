// A span as a clock shows it: 2:05, or 1:01:01 once there are hours. To the nearest second, and 0:00 when it is not known or not positive.
export function clockDuration(ms) {
  const total = Number.isFinite(ms) && ms > 0 ? Math.round(ms / 1000) : 0;
  const hours = Math.floor(total / 3600), minutes = Math.floor(total % 3600 / 60), seconds = total % 60;
  const pair = value => String(value).padStart(2, '0');
  return hours ? `${hours}:${pair(minutes)}:${pair(seconds)}` : `${minutes}:${pair(seconds)}`;
}

// A span in the words the roster uses: seconds under a minute, then minutes with the seconds that are left (90 s is "1 min 30 s"), to the
// nearest second.
export function spoken(ms) {
  if (ms == null) return 'unknown';
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total} s`;
  const minutes = Math.floor(total / 60), seconds = total % 60;
  return seconds ? `${minutes} min ${seconds} s` : `${minutes} min`;
}

// An exam's length in the units `spoken` uses for its grace, but in whole hours when there are some: 2 h, 1 h 30 min, 45 min, 90 s.
export function examLength(seconds) {
  if (seconds == null || !Number.isFinite(seconds) || seconds < 0) return 'unknown';
  const whole = Math.round(seconds);
  const parts = [[Math.floor(whole / 3600), 'h'], [Math.floor(whole / 60) % 60, 'min'], [whole % 60, 's']].filter(([amount]) => amount > 0).map(([amount, unit]) => `${amount} ${unit}`);
  return parts.length ? parts.join(' ') : '0 s';
}
