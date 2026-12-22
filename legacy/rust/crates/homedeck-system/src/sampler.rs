//! Rates from the difference between two readings of the cumulative counters.

use std::collections::HashMap;
use std::time::Instant;

use serde::Serialize;

use crate::model::ProcessInfo;

const NANOS_PER_MILLI: u128 = 1_000_000;
const NANOS_PER_SEC: u128 = 1_000_000_000;
const FULL_PERCENT: f64 = 100.0;

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct ProcessSample {
    #[serde(flatten)]
    pub info: ProcessInfo,
    /// Share of the whole machine, 0..=100.
    pub cpu_percent: Option<f32>,
    pub disk_read_per_sec: Option<u64>,
    pub disk_write_per_sec: Option<u64>,
}

#[derive(Debug, Clone, Copy)]
struct Counters {
    started_at_ms: u64,
    cpu_time_ms: Option<u64>,
    read: Option<u64>,
    written: Option<u64>,
}

#[derive(Debug, Clone)]
struct Previous {
    taken: Instant,
    counters: HashMap<u32, Counters>,
}

/// Remembers the previous reading. A rate is `None` on the first sample, for a process
/// not seen before (including a reused pid), and where a counter is unavailable.
#[derive(Debug, Clone, Default)]
pub struct Sampler {
    previous: Option<Previous>,
}

impl Sampler {
    pub fn sample(
        &mut self,
        processes: Vec<ProcessInfo>,
        now: Instant,
        logical_cpus: u32,
    ) -> Vec<ProcessSample> {
        let previous = self.previous.take();
        let elapsed_nanos = previous.as_ref().map_or(0, |previous| {
            now.saturating_duration_since(previous.taken).as_nanos()
        });
        let mut counters = HashMap::with_capacity(processes.len());
        let samples = processes
            .into_iter()
            .map(|info| {
                let current = info.started_at_ms.map(|started_at_ms| Counters {
                    started_at_ms,
                    cpu_time_ms: info.cpu_time_ms,
                    read: info.disk_read_bytes,
                    written: info.disk_written_bytes,
                });
                let earlier = current.and_then(|current| {
                    previous
                        .as_ref()?
                        .counters
                        .get(&info.pid)
                        .filter(|earlier| earlier.started_at_ms == current.started_at_ms)
                });
                let mut sample = ProcessSample {
                    info,
                    cpu_percent: None,
                    disk_read_per_sec: None,
                    disk_write_per_sec: None,
                };
                if let (Some(current), Some(earlier)) = (current, earlier) {
                    sample.cpu_percent = delta(earlier.cpu_time_ms, current.cpu_time_ms)
                        .and_then(|used| cpu_percent(used, elapsed_nanos, logical_cpus));
                    sample.disk_read_per_sec = delta(earlier.read, current.read)
                        .and_then(|bytes| per_second(bytes, elapsed_nanos));
                    sample.disk_write_per_sec = delta(earlier.written, current.written)
                        .and_then(|bytes| per_second(bytes, elapsed_nanos));
                }
                if let Some(current) = current {
                    counters.insert(sample.info.pid, current);
                }
                sample
            })
            .collect();
        self.previous = Some(Previous {
            taken: now,
            counters,
        });
        samples
    }
}

/// `None` when either reading is missing or the counter went backwards.
fn delta(earlier: Option<u64>, current: Option<u64>) -> Option<u64> {
    current?.checked_sub(earlier?)
}

fn cpu_percent(used_ms: u64, elapsed_nanos: u128, logical_cpus: u32) -> Option<f32> {
    let capacity = elapsed_nanos.checked_mul(u128::from(logical_cpus))?;
    if capacity == 0 {
        return None;
    }
    let used = u128::from(used_ms) * NANOS_PER_MILLI;
    let share = used as f64 / capacity as f64 * FULL_PERCENT;
    // Counter granularity can put a busy process a little past the interval.
    Some(share.clamp(0.0, FULL_PERCENT) as f32)
}

fn per_second(bytes: u64, elapsed_nanos: u128) -> Option<u64> {
    let rate = (u128::from(bytes) * NANOS_PER_SEC).checked_div(elapsed_nanos)?;
    Some(u64::try_from(rate).unwrap_or(u64::MAX))
}

#[cfg(test)]
mod tests {
    use std::time::Duration;

    use super::*;

    fn process(pid: u32, started: Option<u64>, cpu: u64, read: u64, written: u64) -> ProcessInfo {
        let mut info = ProcessInfo::bare(pid, "p".to_owned());
        info.started_at_ms = started;
        info.cpu_time_ms = Some(cpu);
        info.disk_read_bytes = Some(read);
        info.disk_written_bytes = Some(written);
        info
    }

    fn rates(sample: &ProcessSample) -> (Option<f32>, Option<u64>, Option<u64>) {
        (
            sample.cpu_percent,
            sample.disk_read_per_sec,
            sample.disk_write_per_sec,
        )
    }

    fn two_samples(first: ProcessInfo, second: ProcessInfo, gap: Duration) -> ProcessSample {
        let mut sampler = Sampler::default();
        let start = Instant::now();
        sampler.sample(vec![first], start, 4);
        sampler.sample(vec![second], start + gap, 4).remove(0)
    }

    #[test]
    fn the_first_sample_has_no_rates() {
        let mut sampler = Sampler::default();
        let samples = sampler.sample(vec![process(1, Some(5), 10, 20, 30)], Instant::now(), 4);
        assert_eq!(rates(&samples[0]), (None, None, None));
        assert_eq!(samples[0].info.pid, 1);
    }

    #[test]
    fn rates_come_from_the_difference_over_the_interval() {
        // 2000 ms of CPU over 2 s on 4 CPUs is a quarter of the machine.
        let sample = two_samples(
            process(1, Some(5), 1_000, 100, 1_000),
            process(1, Some(5), 3_000, 4_100, 1_000),
            Duration::from_secs(2),
        );
        assert_eq!(rates(&sample), (Some(25.0), Some(2_000), Some(0)));
    }

    #[test]
    fn a_reused_pid_starts_over() {
        let sample = two_samples(
            process(1, Some(5), 1_000, 100, 100),
            process(1, Some(6), 3_000, 500, 500),
            Duration::from_secs(1),
        );
        assert_eq!(rates(&sample), (None, None, None));
    }

    #[test]
    fn a_process_without_a_start_time_never_gets_rates() {
        let sample = two_samples(
            process(1, None, 1_000, 100, 100),
            process(1, None, 3_000, 500, 500),
            Duration::from_secs(1),
        );
        assert_eq!(rates(&sample), (None, None, None));
    }

    #[test]
    fn a_counter_going_backwards_or_missing_gives_no_rate() {
        let mut second = process(1, Some(5), 500, 600, 700);
        second.disk_written_bytes = None;
        let sample = two_samples(
            process(1, Some(5), 1_000, 100, 100),
            second,
            Duration::from_secs(1),
        );
        assert_eq!(rates(&sample), (None, Some(500), None));
    }

    #[test]
    fn cpu_is_capped_at_the_whole_machine() {
        let sample = two_samples(
            process(1, Some(5), 0, 0, 0),
            process(1, Some(5), 100_000, 0, 0),
            Duration::from_secs(1),
        );
        assert_eq!(sample.cpu_percent, Some(100.0));
    }

    #[test]
    fn no_elapsed_time_or_no_cpus_gives_no_rate() {
        let sample = two_samples(
            process(1, Some(5), 0, 0, 0),
            process(1, Some(5), 10, 10, 10),
            Duration::ZERO,
        );
        assert_eq!(rates(&sample), (None, None, None));
        assert_eq!(cpu_percent(10, NANOS_PER_SEC, 0), None);
    }

    #[test]
    fn a_process_missing_from_one_reading_is_forgotten() {
        let mut sampler = Sampler::default();
        let start = Instant::now();
        let second = Duration::from_secs(1);
        sampler.sample(vec![process(1, Some(5), 0, 0, 0)], start, 1);
        sampler.sample(Vec::new(), start + second, 1);
        let samples = sampler.sample(vec![process(1, Some(5), 9, 9, 9)], start + second * 2, 1);
        assert_eq!(rates(&samples[0]), (None, None, None));
    }

    #[test]
    fn a_sample_serializes_flat() {
        let sample = two_samples(
            process(1, Some(5), 0, 0, 0),
            process(1, Some(5), 0, 8, 0),
            Duration::from_secs(1),
        );
        let json = serde_json::to_value(sample).unwrap();
        assert_eq!(json["pid"], 1);
        assert_eq!(json["started_at_ms"], 5);
        assert_eq!(json["cpu_percent"], 0.0);
        assert_eq!(json["disk_read_per_sec"], 8);
        assert!(json["protection"].is_null());
        assert!(json.get("info").is_none());
    }
}
