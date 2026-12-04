/** Direct authenticated API regression coverage for participant usernames. */

import { randomUUID } from 'node:crypto';
import { test, expect } from '@playwright/test';
import { ADMIN_USERNAME, ADMIN_PASSWORD } from '../fixtures/auth';

test('API-01 — add_participant rejects blank usernames and accepts a nonblank username', async ({ request }) => {
	const apiUrl = process.env.POSTGREST_URL;
	if (!apiUrl) throw new Error('POSTGREST_URL is required; run via bash tests/e2e/run.sh');

	const login = await request.post(`${apiUrl}/rpc/login`, {
		data: { username: ADMIN_USERNAME, password: ADMIN_PASSWORD }
	});
	expect(login.status(), 'fixture admin login').toBe(200);
	const { token } = await login.json();
	expect(typeof token, 'login returned a token').toBe('string');
	expect(Boolean(token), 'token is nonempty').toBe(true);
	const call = (username: string | null) =>
		request.post(`${apiUrl}/rpc/add_participant`, {
			headers: { Authorization: `Bearer ${token}` },
			data: { username, password: 'validation-test-password', properties: {} }
		});

	for (const [label, username] of [
		['empty', ''],
		['spaces only', '   '],
		['tabs and newlines', '\t\n'],
		['mixed ASCII whitespace', ' \t\n\r\f\v '],
		['null', null]
	] as const) {
		await test.step(`reject ${label}`, async () => {
			const response = await call(username);
			expect(response.status()).toBe(400);
			expect(await response.json()).toMatchObject({ code: '22023' });
		});
	}

	await test.step('accept a nonblank username', async () => {
		const accepted = await call(`api-validation-${randomUUID()}`);
		expect(accepted.status()).toBe(204);
	});
});
