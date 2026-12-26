import { multipartRequest, viewerRequest } from "../lib/viewer-api-core";

describe("cookie mutation headers", () => {
  const original = global.fetch;

  afterEach(() => {
    global.fetch = original;
    document.cookie = "bitriver_csrf=; Max-Age=0; Path=/";
    jest.restoreAllMocks();
  });

  it("only sends the token to the configured API on mutations", async () => {
    document.cookie = "bitriver_csrf=test-token; Path=/";
    const fetcher = jest.fn().mockResolvedValue({ ok: true, status: 204 });
    global.fetch = fetcher;
    await viewerRequest("/api/auth/session", { method: "DELETE" });
    await viewerRequest("/api/viewer/me");
    await viewerRequest("https://unrelated.example/api", { method: "POST" });
    expect(fetcher.mock.calls.map(([, init]) => init.headers.get("X-CSRF-Token"))).toEqual([
      "test-token", null, null,
    ]);
  });

  it("sets the CSRF header on multipart XHR", async () => {
    document.cookie = "bitriver_csrf=upload-token; Path=/";
    const headers = jest.spyOn(XMLHttpRequest.prototype, "setRequestHeader");
    jest.spyOn(XMLHttpRequest.prototype, "send").mockImplementation(function (this: XMLHttpRequest) {
      this.dispatchEvent(new Event("error"));
    });
    await expect(multipartRequest("/api/uploads", new FormData())).rejects.toThrow("upload failed");
    expect(headers).toHaveBeenCalledWith("X-CSRF-Token", "upload-token");
  });
});
