import http from 'k6/http';
import { check, sleep } from 'k6';

const baseUrl = (__ENV.BASE_URL || '').replace(/\/+$/, '');
const token = __ENV.TOKEN || '';
const mode = __ENV.MODE || 'hpa';

if (!baseUrl || !token) {
  throw new Error('BASE_URL and TOKEN environment variables are required');
}

const maxVUs = Number(__ENV.MAX_VUS || 50);
const holdDuration = __ENV.HOLD_DURATION || '2m';
const steadyVUs = Number(__ENV.VUS || 8);
const steadyDuration = __ENV.DURATION || '75s';

export const options =
  mode === 'steady'
    ? {
        vus: steadyVUs,
        duration: steadyDuration,
        thresholds: {
          http_req_failed: ['rate==0'],
          checks: ['rate==1'],
        },
      }
    : {
        stages: [
          { duration: '20s', target: Math.max(1, Math.ceil(maxVUs / 2)) },
          { duration: '20s', target: maxVUs },
          { duration: holdDuration, target: maxVUs },
          { duration: '10s', target: 0 },
        ],
        thresholds: {
          http_req_failed: ['rate<0.01'],
        },
      };

export default function () {
  const res = http.get(`${baseUrl}/api/feed`, {
    headers: { Authorization: `Bearer ${token}` },
  });

  check(res, {
    'status is 200': (r) => r.status === 200,
    'body has posts array': (r) => {
      try {
        const body = r.json();
        return Array.isArray(body && body.posts);
      } catch (_) {
        return false;
      }
    },
  });

  sleep(mode === 'steady' ? 0.2 : 0.05);
}
