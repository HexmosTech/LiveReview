import { groupDatadogServiceSignals, datadogSignalRank, DatadogServiceSignal } from './datadogSignals';

const row = (overrides: Partial<DatadogServiceSignal>): DatadogServiceSignal => ({
  service_name: 'svc',
  signal_type: 'datadog_error_rate',
  value: 0.1,
  event_count: 0,
  correlation_level: 'service',
  ...overrides,
});

describe('groupDatadogServiceSignals', () => {
  it('keeps every service instead of collapsing to the alphabetically-first one', () => {
    const groups = groupDatadogServiceSignals([
      row({ service_name: 'prodwatch-auth', signal_type: 'datadog_error_rate' }),
      row({ service_name: 'prodwatch-billing', signal_type: 'datadog_incident_count' }),
      row({ service_name: 'prodwatch-cache', signal_type: 'datadog_p95_latency_ms' }),
      row({ service_name: 'prodwatch-worker', signal_type: 'datadog_slo_burn' }),
    ]);

    expect(groups.map((g) => g.serviceName)).toEqual([
      'prodwatch-billing',
      'prodwatch-worker',
      'prodwatch-auth',
      'prodwatch-cache',
    ]);
  });

  it('orders each service’s signals by severity', () => {
    const groups = groupDatadogServiceSignals([
      row({ service_name: 'svc', signal_type: 'datadog_infra_saturation' }),
      row({ service_name: 'svc', signal_type: 'datadog_error_rate' }),
      row({ service_name: 'svc', signal_type: 'datadog_incident_count' }),
      row({ service_name: 'svc', signal_type: 'datadog_alert_violations' }),
    ]);

    expect(groups).toHaveLength(1);
    expect(groups[0].rows.map((r) => r.signal_type)).toEqual([
      'datadog_incident_count',
      'datadog_alert_violations',
      'datadog_error_rate',
      'datadog_infra_saturation',
    ]);
    expect(groups[0].level).toBe('service');
  });

  it('marks a group as dependency when it has no service-level rows', () => {
    const groups = groupDatadogServiceSignals([
      row({ service_name: 'svc', signal_type: 'datadog_dependency_errors', correlation_level: 'dependency', peer_service: 'db' }),
    ]);
    expect(groups[0].level).toBe('dependency');
  });

  it('carries the service URL from any row that has one', () => {
    const groups = groupDatadogServiceSignals([
      row({ service_name: 'svc', signal_type: 'datadog_error_rate' }),
      row({ service_name: 'svc', signal_type: 'datadog_slo_burn', service_url: 'https://app.datadoghq.com/apm/services/svc?env=prod' }),
    ]);
    expect(groups[0].serviceURL).toBe('https://app.datadoghq.com/apm/services/svc?env=prod');
  });

  it('ranks unknown signal types last', () => {
    expect(datadogSignalRank('datadog_incident_count')).toBeLessThan(datadogSignalRank('datadog_slo_burn'));
    expect(datadogSignalRank('something_new')).toBeGreaterThan(datadogSignalRank('datadog_dependency_errors'));
  });
});
