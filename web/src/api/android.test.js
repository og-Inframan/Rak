import { afterEach, describe, expect, it, vi } from 'vitest';
import { json, mockFetch } from '../test/helpers.jsx';
import { androidOf, buildAndroid, filenameOf, getAndroid, newAndroidVersion, updateAndroid } from './android.js';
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
    });
    const empty = androidOf(null);
    expect(empty.available).toBe(false);
    expect(empty.locked).toBe(false);
    expect(empty.assetLinks).toEqual({ state: 'none', url: '' });
    expect(androidOf({ android: { asset_links: { state: 'something else' } } }).assetLinks.state).toBe('none');
  });

  it('reads a file name from Content-Disposition, and never a path', () => {
    expect(filenameOf('attachment; filename="apni-dukaan-1.0.0.apk"')).toBe('apni-dukaan-1.0.0.apk');
    expect(filenameOf('attachment; filename=apni-dukaan-1.0.0.aab')).toBe('apni-dukaan-1.0.0.aab');
    expect(filenameOf("attachment; filename*=UTF-8''apni%20dukaan-1.0.0.apk; filename=\"x.apk\"")).toBe('apni dukaan-1.0.0.apk');
    expect(filenameOf('attachment; filename="../../etc/passwd"')).toBe('passwd');
    expect(filenameOf('attachment; filename="C:\\\\files\\\\a.apk"')).toBe('a.apk');
    expect(filenameOf('attachment; filename=".."')).toBe('');
    expect(filenameOf('attachment')).toBe('');
    expect(filenameOf(null)).toBe('');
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
      'POST /api/projects/p1/android/build': json({ error: 'Android apps are not set up here.', code: 'not_set_up' }, { status: 503 }),
    });
    const locked = await updateAndroid('p1', { packageId: 'x.y' }).catch((e) => e);
    expect(locked).toBeInstanceOf(ApiError);
    expect(locked.message).toBe('The package name is fixed once a file has been downloaded.');
    expect(locked.code).toBe('package_locked');
    expect(locked.status).toBe(409);
    const unset = await buildAndroid('p1', 'apk').catch((e) => e);
    expect(unset.message).toBe('Android apps are not set up here.');
    expect(unset.code).toBe('not_set_up');
  });

  it('hands back the built file, its name and the upload key', async () => {
    const { calls } = mockFetch({
      'POST /api/projects/p1/android/build': () =>
        new Response('bundle', {
          status: 200,
          headers: { 'Content-Type': 'application/octet-stream', 'X-Upload-SHA256': 'AB:CD' },
        }),
    });
    const file = await buildAndroid('p1', 'aab', { fallbackName: 'rosies-bakery-1.0.0.aab' });
    expect(file.filename).toBe('rosies-bakery-1.0.0.aab');
    expect(file.uploadSha256).toBe('AB:CD');
    expect(await file.blob.text()).toBe('bundle');
    expect(calls[0].body).toEqual({ kind: 'aab' });
    expect(calls[0].headers.get('Accept')).toMatch(/application\/vnd\.android\.package-archive/);
  });
});
