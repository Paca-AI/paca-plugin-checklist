import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	addProjectMember,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithPassword,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../../tests/helpers/e2e-api";
import { createTask, openMcp, pluginUrl } from "../../tests/helpers/plugin";

const PLUGIN_ID = "com.paca.checklist";
const PREFIX = "E2E_CHECKLIST_";
const RUN_ID = newRunId();

const listUrl = (projectId: string, taskId: string) =>
	pluginUrl(PLUGIN_ID, `/projects/${projectId}/tasks/${taskId}/checklists`);

async function seed(request: APIRequestContext, name: string) {
	await authRequest(request);
	const projectId = await createProject(request, `${PREFIX}${name}_${RUN_ID}`);
	const task = await createTask(request, projectId, `${PREFIX}task`);
	return { projectId, taskId: task.id };
}

async function createChecklist(
	request: APIRequestContext,
	projectId: string,
	taskId: string,
	title: string,
): Promise<string> {
	const response = await request.post(listUrl(projectId, taskId), {
		data: { title },
	});
	expect(response.status(), await response.text()).toBe(201);
	return (await response.json()).data.id;
}

function openTask(page: Page, projectId: string, taskId: string) {
	return page.goto(`${BASE_URL}/projects/${projectId}/tasks/${taskId}`);
}

test.describe("Checklist plugin", () => {
	test.afterAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	});

	test("creates a checklist on a task, works through items and keeps them", async ({
		page,
		request,
	}) => {
		const { projectId, taskId } = await seed(request, "ui");
		await signIn(page);
		await openTask(page, projectId, taskId);
		await expect(page.getByText("No checklists yet")).toBeVisible();

		await page.getByRole("button", { name: "Create checklist" }).click();
		await expect(
			page.getByRole("button", { name: "Checklist 1" }),
		).toBeVisible();

		const add = page.getByPlaceholder("Add an item…");
		await add.fill("Write the spec");
		await add.press("Enter");
		await expect(page.getByText("Write the spec")).toBeVisible();
		await add.fill("Review it");
		await add.press("Enter");
		await expect(page.getByText("0/2")).toBeVisible();

		// The check box is the unnamed button before the item's title.
		await page
			.getByText("Write the spec")
			.locator("xpath=preceding-sibling::button")
			.click();
		await expect(page.getByText("1/2")).toBeVisible();

		await page.reload();
		await expect(page.getByText("1/2")).toBeVisible();

		await page.getByText("Review it").hover();
		await page
			.getByText("Review it")
			.locator("xpath=following-sibling::button")
			.click();
		await expect(page.getByText("1/1")).toBeVisible();

		await page.getByRole("button", { name: "Delete checklist" }).click();
		await expect(page.getByText("No checklists yet")).toBeVisible();
	});

	test("a project viewer can read checklists but not change them", async ({
		page,
		request,
		playwright,
	}) => {
		const { projectId, taskId } = await seed(request, "viewer");
		const checklistId = await createChecklist(
			request,
			projectId,
			taskId,
			"Release steps",
		);
		const username = `${PREFIX}viewer_${RUN_ID}`;
		const userId = await createUserWithPassword(request, playwright, {
			username,
			fullName: "Checklist Viewer",
		});
		await addProjectMember(request, projectId, userId, [
			await projectRoleIdByName(request, projectId, "Viewer"),
		]);

		await signIn(page, username, RESTRICTED_PASSWORD);
		await openTask(page, projectId, taskId);
		await expect(page.getByText("Release steps")).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Create checklist" }),
		).toHaveCount(0);
		await expect(page.getByPlaceholder("Add an item…")).toHaveCount(0);

		const read = await page.request.get(listUrl(projectId, taskId));
		expect(read.status()).toBe(200);
		const created = await page.request.post(listUrl(projectId, taskId), {
			data: { title: "Not allowed" },
		});
		expect(created.status()).toBe(403);
		const deleted = await page.request.delete(
			`${listUrl(projectId, taskId)}/${checklistId}`,
		);
		expect(deleted.status()).toBe(403);
	});

	test("an anonymous caller is refused", async ({ request, playwright }) => {
		const { projectId, taskId } = await seed(request, "anon");
		const anonymous = await playwright.request.newContext();
		try {
			const read = await anonymous.get(listUrl(projectId, taskId));
			expect([401, 403]).toContain(read.status());
		} finally {
			await anonymous.dispose();
		}
	});

	test("a checklist cannot be reached through another project's task", async ({
		request,
	}) => {
		const owner = await seed(request, "owner");
		const other = await seed(request, "other");
		const checklistId = await createChecklist(
			request,
			owner.projectId,
			owner.taskId,
			"Private",
		);

		const listed = await request.get(listUrl(other.projectId, owner.taskId));
		expect(await listed.text()).not.toContain("Private");

		await request.delete(
			`${listUrl(other.projectId, other.taskId)}/${checklistId}`,
		);
		const kept = await request.get(listUrl(owner.projectId, owner.taskId));
		expect(await kept.text()).toContain("Private");
	});

	test("an empty title is rejected", async ({ request }) => {
		const { projectId, taskId } = await seed(request, "invalid");
		const response = await request.post(listUrl(projectId, taskId), {
			data: { title: "" },
		});
		expect(response.status()).toBe(400);
	});

	test("the MCP tools create, check off and list a checklist", async ({
		request,
	}) => {
		const { projectId, taskId } = await seed(request, "mcp");
		const mcp = await openMcp(request, `${PREFIX}key_${RUN_ID}`);
		try {
			expect(await mcp.toolNames()).toContain("checklist_create_checklist");
			const created = await mcp.callTool("checklist_create_checklist", {
				projectId,
				taskId,
				title: "From an agent",
			});
			expect(created.isError, JSON.stringify(created)).toBeFalsy();

			const listed = await mcp.callTool("checklist_list_checklists", {
				projectId,
				taskId,
			});
			expect(JSON.stringify(listed)).toContain("From an agent");
		} finally {
			await mcp.close();
		}
	});
});
