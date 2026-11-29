import { afterEach, describe, expect, it, vi } from 'vitest';
import { json, mockFetch } from '../test/helpers.jsx';
import { androidBuildOf, androidOf, getAndroid, newAndroidVersion, startAndroidBuild, updateAndroid } from './android.js';
import { ApiError } from './client.js';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the Android app as the api answers it', () => {
  it('reads every field, and answers safe defaults for what is missing', () => {
    expect(
      androidOf({
        android: {
          available: true,
          reason: '',
          package_id: 'live.inframan.apnidukaan',
          app_name: 'Apni Dukaan · Sidhpura',
          launcher_name: 'Apni Dukaan',
          version_code: 3,
          version_name: '1.0.2',
          host: 'web-apni.example.live',
          locked: true,
          upload_sha256: 'AB:CD',
          play_sha256: 'EF:01',
          asset_links: { state: 'live', url: 'https://web-apni.example.live/.well-known/assetlinks.json' },
        },
      }),
    ).toEqual({
      available: true,
      reason: '',
      packageId: 'live.inframan.apnidukaan',
      appName: 'Apni Dukaan · Sidhpura',
      launcherName: 'Apni Dukaan',
      versionCode: 3,
      versionName: '1.0.2',
      host: 'web-apni.example.live',
      locked: true,
      uploadSha256: 'AB:CD',
      playSha256: 'EF:01',
      assetLinks: { state: 'live', url: 'https://web-apni.example.live/.well-known/assetlinks.json' },
      builds: [],
    });
    const empty = androidOf(null);
    expect(empty.available).toBe(false);
    expect(empty.locked).toBe(false);
    expect(empty.assetLinks).toEqual({ state: 'none', url: '' });
    expect(androidOf({ android: { asset_links: { state: 'something else' } } }).assetLinks.state).toBe('none');
  });

  it('reads a build, and follows no download address but RAK’s own', () => {
    const ready = {
      id: 'b1',
      kind: 'aab',
      status: 'ready',
      version_code: 2,
      version_name: '1.0.1',
      filename: 'apni-dukaan-1.0.1.aab',
      size: 2200000,
      created_at: '2026-11-29T06:00:00Z',
      finished_at: '2026-11-29T06:01:10Z',
      expires_at: '2026-11-30T06:01:10Z',
      download_url: '/api/projects/p1/android/builds/b1/file',
    };
    expect(androidBuildOf(ready)).toEqual({
      id: 'b1',
      kind: 'aab',
      status: 'ready',
      versionCode: 2,
      versionName: '1.0.1',
      filename: 'apni-dukaan-1.0.1.aab',
      size: 2200000,
      error: '',
      createdAt: '2026-11-29T06:00:00Z',
      finishedAt: '2026-11-29T06:01:10Z',
      expiresAt: '2026-11-30T06:01:10Z',
      downloadUrl: '/api/projects/p1/android/builds/b1/file',
    });
    expect(androidBuildOf({ ...ready, download_url: 'https://elsewhere.example/file' }).downloadUrl).toBe('');
    expect(androidBuildOf({ status: 'odd', kind: 'zip' })).toMatchObject({ status: 'failed', kind: 'apk', downloadUrl: '' });
    expect(androidOf({ android: { builds: [ready] } }).builds).toHaveLength(1);
  });
});

describe('the Android routes', () => {
  it('reads, saves and raises the version with the api', async () => {
    const { calls } = mockFetch({
      'GET /api/projects/p%201/android': json({ android: { available: false, reason: 'plan' } }),
      'PUT /api/projects/p%201/android': json({ android: { available: true, package_id: 'in.apni.dukaan' } }),
      'POST /api/projects/p%201/android/version': json({ android: { available: true, version_code: 2, version_name: '1.0.1' } }),
    });
    expect(await getAndroid('p 1')).toMatchObject({ available: false, reason: 'plan' });
    expect(await updateAndroid('p 1', { packageId: 'in.apni.dukaan', playSha256: 'AB' })).toMatchObject({ packageId: 'in.apni.dukaan' });
    expect(await newAndroidVersion('p 1')).toMatchObject({ versionCode: 2, versionName: '1.0.1' });
    expect(calls[0].headers.get('X-RAK')).toBeNull();
    expect(calls[1].body).toEqual({ package_id: 'in.apni.dukaan', play_sha256: 'AB' });
    expect(calls[1].headers.get('X-RAK')).toBe('1');
    expect(calls[2].headers.get('X-RAK')).toBe('1');
    expect(calls.every((c) => c.init.credentials === 'same-origin')).toBe(true);
  });

  it('reads a refusal written {error: {code, message}} as its sentence and code', async () => {
    mockFetch({
      'PUT /api/projects/p1/android': json(
        { error: { code: 'package_locked', message: 'The package name is fixed once a file has been downloaded.' } },
        { status: 409 },
      ),
      'POST /api/projects/p1/android/builds': json({ error: 'Android apps are not set up here.', code: 'not_set_up' }, { status: 503 }),
    });
    const locked = await updateAndroid('p1', { packageId: 'x.y' }).catch((e) => e);
    expect(locked).toBeInstanceOf(ApiError);
    expect(locked.message).toBe('The package name is fixed once a file has been downloaded.');
    expect(locked.code).toBe('package_locked');
    expect(locked.status).toBe(409);
    const unset = await startAndroidBuild('p1', 'apk').catch((e) => e);
    expect(unset.message).toBe('Android apps are not set up here.');
    expect(unset.code).toBe('not_set_up');
  });

  it('starts a build, and answers it with the card as it is then', async () => {
    const { calls } = mockFetch({
      'POST /api/projects/p1/android/builds': json(
        {
          android: { available: true, builds: [{ id: 'b1', kind: 'apk', status: 'building' }] },
          build: { id: 'b1', kind: 'apk', status: 'building', version_name: '1.0.0' },
          started: true,
        },
        { status: 202 },
      ),
    });
    const out = await startAndroidBuild('p1', 'apk');
    expect(out.started).toBe(true);
    expect(out.build).toMatchObject({ id: 'b1', status: 'building', versionName: '1.0.0' });
    expect(out.app.builds[0]).toMatchObject({ id: 'b1', status: 'building' });
    expect(calls[0].body).toEqual({ kind: 'apk' });
    expect(calls[0].headers.get('X-RAK')).toBe('1');
  });
});
