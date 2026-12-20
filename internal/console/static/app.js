(() => {
  const loginEl = document.getElementById("login");
  const appEl = document.getElementById("app");
  const viewEl = document.getElementById("view");
  const bannerEl = document.getElementById("banner");
  const navEl = document.getElementById("nav");
  const pages = [
    ["overview", "Overview"],
    ["secrets", "Secrets"],
    ["parameters", "Parameters"],
    ["iam", "IAM"],
    ["s3", "S3"],
    ["sqs", "SQS"],
    ["lambda", "Lambda"],
    ["ec2", "EC2"],
  ];

  let csrf = "";
  let page = "overview";

  function showBanner(msg) {
    bannerEl.hidden = !msg;
    bannerEl.textContent = msg || "";
  }

  function el(tag, attrs, children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [k, v] of Object.entries(attrs)) {
        if (k === "text") node.textContent = v;
        else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2), v);
        else if (v !== undefined && v !== null) node.setAttribute(k, v);
      }
    }
    for (const child of children || []) {
      if (child) node.appendChild(child);
    }
    return node;
  }

  async function api(path, opts) {
    const options = Object.assign({ credentials: "same-origin", headers: {} }, opts || {});
    options.headers = Object.assign({}, options.headers);
    if (options.body && !options.headers["Content-Type"]) {
      options.headers["Content-Type"] = "application/json";
    }
    if (options.method && options.method !== "GET") {
      options.headers["X-CSRF-Token"] = csrf;
    }
    const res = await fetch(path, options);
    let data = {};
    try { data = await res.json(); } catch (_) { data = {}; }
    if (res.status === 401) {
      csrf = "";
      showLogin();
      throw new Error("authentication required");
    }
    if (!res.ok || data.ok === false) {
      throw new Error(data.error || ("request failed (" + res.status + ")"));
    }
    return data;
  }

  function showLogin() {
    appEl.classList.add("hidden");
    loginEl.classList.remove("hidden");
  }

  function showApp() {
    loginEl.classList.add("hidden");
    appEl.classList.remove("hidden");
    renderNav();
    loadPage();
  }

  function renderNav() {
    navEl.replaceChildren();
    for (const [id, label] of pages) {
      navEl.appendChild(el("button", {
        type: "button",
        class: id === page ? "active" : "",
        text: label,
        onclick: () => { page = id; renderNav(); loadPage(); },
      }));
    }
  }

  async function loadPage() {
    showBanner("");
    viewEl.replaceChildren(el("p", { class: "muted", text: "Loading…" }));
    try {
      if (page === "overview") await renderOverview();
      else if (page === "secrets") await renderSecrets();
      else if (page === "parameters") await renderParameters();
      else if (page === "iam") await renderIAM();
      else if (page === "s3") await renderS3();
      else if (page === "sqs") await renderSQS();
      else if (page === "lambda") await renderLambda();
      else if (page === "ec2") await renderEC2();
    } catch (err) {
      viewEl.replaceChildren();
      showBanner(err.message);
    }
  }

  function table(headers, rows) {
    const thead = el("thead", null, [el("tr", null, headers.map((h) => el("th", { text: h })))]);
    const tbody = el("tbody", null, rows);
    return el("table", null, [thead, tbody]);
  }

  async function renderOverview() {
    const data = await api("/console/api/overview");
    const stats = [
      ["Secrets", data.secrets],
      ["Parameters", data.parameters],
      ["Access keys", data.accessKeys],
      ["IAM users", data.iamUsers],
      ["Buckets", data.buckets],
      ["Queues", data.queues],
      ["Functions", data.functions],
      ["Instances", data.instances],
    ];
    const grid = el("div", { class: "grid" }, stats.map(([label, n]) =>
      el("div", { class: "stat" }, [el("span", { class: "muted", text: label }), el("b", { text: String(n ?? 0) })])
    ));
    const refresh = el("button", {
      type: "button",
      text: "Reload from disk",
      onclick: async () => {
        try {
          await api("/console/api/refresh", { method: "POST", body: "{}" });
          await renderOverview();
        } catch (err) { showBanner(err.message); }
      },
    });
    viewEl.replaceChildren(el("h2", { text: "Overview" }), grid, el("p", null, [refresh]));
  }

  async function renderSecrets() {
    const data = await api("/console/api/secrets");
    const form = el("form", { class: "inline" }, [
      field("Name", "name"),
      field("Region", "region", "us-east-1"),
      field("Value", "secretString"),
      el("button", { type: "submit", text: "Create secret" }),
    ]);
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      try {
        await api("/console/api/secrets", {
          method: "POST",
          body: JSON.stringify({
            name: fd.get("name"),
            region: fd.get("region"),
            secretString: fd.get("secretString"),
          }),
        });
        await renderSecrets();
      } catch (err) { showBanner(err.message); }
    });
    const rows = (data.secrets || []).map((s) => {
      const valueCell = el("td", { class: "secret", text: "••••••••" });
      return el("tr", null, [
        el("td", { text: s.name }),
        el("td", { text: s.region }),
        valueCell,
        el("td", null, [el("div", { class: "row-actions" }, [
          el("button", { type: "button", class: "ghost", text: "Reveal", onclick: async () => {
            try {
              const got = await api("/console/api/secrets/reveal", { method: "POST", body: JSON.stringify({ name: s.name, region: s.region }) });
              valueCell.textContent = got.secretString;
            } catch (err) { showBanner(err.message); }
          }}),
          el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
            if (!confirm("Delete secret " + s.name + "?")) return;
            try {
              await api("/console/api/secrets", { method: "DELETE", body: JSON.stringify({ name: s.name, region: s.region }) });
              await renderSecrets();
            } catch (err) { showBanner(err.message); }
          }}),
        ])]),
      ]);
    });
    viewEl.replaceChildren(el("h2", { text: "Secrets Manager" }), form, table(["Name", "Region", "Value", ""], rows));
  }

  async function renderParameters() {
    const data = await api("/console/api/parameters");
    const form = el("form", { class: "inline" }, [
      field("Name", "name"),
      field("Region", "region", "us-east-1"),
      field("Value", "value"),
      selectField("Type", "type", ["String", "StringList", "SecureString"]),
      el("button", { type: "submit", text: "Put parameter" }),
    ]);
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      try {
        await api("/console/api/parameters", {
          method: "POST",
          body: JSON.stringify({
            name: fd.get("name"),
            region: fd.get("region"),
            value: fd.get("value"),
            type: fd.get("type"),
            overwrite: true,
          }),
        });
        await renderParameters();
      } catch (err) { showBanner(err.message); }
    });
    const rows = (data.parameters || []).map((p) => {
      const valueCell = el("td", { class: "secret", text: "••••••••" });
      return el("tr", null, [
        el("td", { text: p.name }),
        el("td", { text: p.region }),
        el("td", { text: p.type }),
        valueCell,
        el("td", null, [el("div", { class: "row-actions" }, [
          el("button", { type: "button", class: "ghost", text: "Reveal", onclick: async () => {
            try {
              const got = await api("/console/api/parameters/reveal", { method: "POST", body: JSON.stringify({ name: p.name, region: p.region }) });
              valueCell.textContent = got.value;
            } catch (err) { showBanner(err.message); }
          }}),
          el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
            if (!confirm("Delete parameter " + p.name + "?")) return;
            try {
              await api("/console/api/parameters", { method: "DELETE", body: JSON.stringify({ name: p.name, region: p.region }) });
              await renderParameters();
            } catch (err) { showBanner(err.message); }
          }}),
        ])]),
      ]);
    });
    viewEl.replaceChildren(el("h2", { text: "Parameter Store" }), form, table(["Name", "Region", "Type", "Value", ""], rows));
  }

  async function renderIAM() {
    const data = await api("/console/api/iam/users");
    const form = el("form", { class: "inline" }, [
      field("User name", "name"),
      el("button", { type: "submit", text: "Create user" }),
    ]);
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      try {
        await api("/console/api/iam/users", { method: "POST", body: JSON.stringify({ name: fd.get("name") }) });
        await renderIAM();
      } catch (err) { showBanner(err.message); }
    });
    const wrap = el("div");
    wrap.appendChild(form);
    for (const user of data.users || []) {
      const keys = await api("/console/api/iam/keys?user=" + encodeURIComponent(user.name));
      const keyRows = (keys.keys || []).map((k) => el("tr", null, [
        el("td", { text: k.accessKeyId }),
        el("td", { text: k.status }),
        el("td", null, [el("div", { class: "row-actions" }, [
          el("button", { type: "button", class: "ghost", text: k.status === "Active" ? "Deactivate" : "Activate", onclick: async () => {
            try {
              await api("/console/api/iam/keys", { method: "PATCH", body: JSON.stringify({ user: user.name, accessKeyId: k.accessKeyId, status: k.status === "Active" ? "Inactive" : "Active" }) });
              await renderIAM();
            } catch (err) { showBanner(err.message); }
          }}),
          el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
            if (!confirm("Delete access key " + k.accessKeyId + "?")) return;
            try {
              await api("/console/api/iam/keys", { method: "DELETE", body: JSON.stringify({ user: user.name, accessKeyId: k.accessKeyId }) });
              await renderIAM();
            } catch (err) { showBanner(err.message); }
          }}),
        ])]),
      ]));
      wrap.appendChild(el("h3", { text: user.name }));
      wrap.appendChild(el("p", { class: "muted", text: user.userId + " · " + user.path }));
      wrap.appendChild(el("div", { class: "row-actions" }, [
        el("button", { type: "button", text: "Create access key", onclick: async () => {
          try {
            const created = await api("/console/api/iam/keys", { method: "POST", body: JSON.stringify({ user: user.name }) });
            showAccessKeyModal(user.name, created.accessKeyId, created.secretAccessKey);
          } catch (err) { showBanner(err.message); }
        }}),
        el("button", { type: "button", class: "danger", text: "Delete user", onclick: async () => {
          if (!confirm("Delete user " + user.name + "?")) return;
          try {
            await api("/console/api/iam/users", { method: "DELETE", body: JSON.stringify({ name: user.name }) });
            await renderIAM();
          } catch (err) { showBanner(err.message); }
        }}),
      ]));
      wrap.appendChild(table(["Access key", "Status", ""], keyRows));
    }
    viewEl.replaceChildren(el("h2", { text: "IAM" }), wrap);
  }

  async function renderS3() {
    const data = await api("/console/api/s3/buckets");
    const form = el("form", { class: "inline" }, [
      field("Bucket", "name"),
      field("Region", "region", "us-east-1"),
      el("button", { type: "submit", text: "Create bucket" }),
    ]);
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      try {
        await api("/console/api/s3/buckets", { method: "POST", body: JSON.stringify({ name: fd.get("name"), region: fd.get("region") }) });
        await renderS3();
      } catch (err) { showBanner(err.message); }
    });
    const wrap = el("div");
    wrap.appendChild(form);
    for (const b of data.buckets || []) {
      const objs = await api("/console/api/s3/objects?region=" + encodeURIComponent(b.region) + "&bucket=" + encodeURIComponent(b.name));
      wrap.appendChild(el("h3", { text: b.name + " (" + b.region + ")" }));
      wrap.appendChild(el("button", { type: "button", class: "danger", text: "Delete bucket", onclick: async () => {
        if (!confirm("Delete empty bucket " + b.name + "?")) return;
        try {
          await api("/console/api/s3/buckets", { method: "DELETE", body: JSON.stringify({ name: b.name, region: b.region }) });
          await renderS3();
        } catch (err) { showBanner(err.message); }
      }}));
      const rows = (objs.objects || []).map((o) => el("tr", null, [
        el("td", { text: o.key }),
        el("td", { text: String(o.size) }),
        el("td", null, [el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
          if (!confirm("Delete object " + o.key + "?")) return;
          try {
            await api("/console/api/s3/objects", { method: "DELETE", body: JSON.stringify({ region: b.region, bucket: b.name, key: o.key }) });
            await renderS3();
          } catch (err) { showBanner(err.message); }
        }})]),
      ]));
      wrap.appendChild(table(["Key", "Size", ""], rows));
    }
    viewEl.replaceChildren(el("h2", { text: "S3" }), wrap);
  }

  async function renderSQS() {
    const data = await api("/console/api/sqs/queues");
    const form = el("form", { class: "inline" }, [
      field("Queue", "name"),
      field("Region", "region", "us-east-1"),
      el("button", { type: "submit", text: "Create queue" }),
    ]);
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const fd = new FormData(form);
      try {
        await api("/console/api/sqs/queues", { method: "POST", body: JSON.stringify({ name: fd.get("name"), region: fd.get("region") }) });
        await renderSQS();
      } catch (err) { showBanner(err.message); }
    });
    const rows = (data.queues || []).map((q) => el("tr", null, [
      el("td", { text: q.name }),
      el("td", { text: q.region }),
      el("td", { text: String(q.messageCount) }),
      el("td", null, [el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
        if (!confirm("Delete queue " + q.name + "?")) return;
        try {
          await api("/console/api/sqs/queues", { method: "DELETE", body: JSON.stringify({ name: q.name, region: q.region }) });
          await renderSQS();
        } catch (err) { showBanner(err.message); }
      }})]),
    ]));
    viewEl.replaceChildren(el("h2", { text: "SQS" }), form, table(["Queue", "Region", "Messages", ""], rows));
  }

  async function renderLambda() {
    const data = await api("/console/api/lambda/functions");
    const rows = (data.functions || []).map((fn) => el("tr", null, [
      el("td", { text: fn.name }),
      el("td", { text: fn.region || "" }),
      el("td", { text: fn.imageUri || "" }),
      el("td", null, [el("button", { type: "button", class: "danger", text: "Delete", onclick: async () => {
        if (!confirm("Delete function " + fn.name + "?")) return;
        try {
          await api("/console/api/lambda/functions", { method: "DELETE", body: JSON.stringify({ name: fn.name }) });
          await renderLambda();
        } catch (err) { showBanner(err.message); }
      }})]),
    ]));
    viewEl.replaceChildren(el("h2", { text: "Lambda" }), table(["Function", "Region", "Image", ""], rows));
  }

  async function renderEC2() {
    const data = await api("/console/api/ec2");
    const snap = data.ec2 || {};
    const instRows = (snap.instances || []).map((i) => el("tr", null, [
      el("td", { text: i.id }),
      el("td", { text: i.region }),
      el("td", { text: i.state }),
      el("td", { text: i.ami }),
      el("td", { text: i.publicIpAddress || "" }),
    ]));
    const vpcRows = (snap.vpcs || []).map((v) => el("tr", null, [
      el("td", { text: v.id }),
      el("td", { text: v.region }),
      el("td", { text: v.cidrBlock }),
    ]));
    viewEl.replaceChildren(
      el("h2", { text: "EC2" }),
      el("h3", { text: "Instances" }),
      table(["ID", "Region", "State", "AMI", "Public IP"], instRows),
      el("h3", { text: "VPCs" }),
      table(["ID", "Region", "CIDR"], vpcRows),
    );
  }

  const keyModal = document.getElementById("key-modal");
  const keyModalID = document.getElementById("key-modal-id");
  const keyModalSecret = document.getElementById("key-modal-secret");
  const keyModalStatus = document.getElementById("key-modal-status");
  let pendingKeyUser = "";

  function setModalStatus(msg) {
    keyModalStatus.hidden = !msg;
    keyModalStatus.textContent = msg || "";
  }

  function copyViaHiddenTextarea(value) {
    const ta = document.createElement("textarea");
    ta.value = value;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.left = "-9999px";
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    let copied = false;
    try { copied = document.execCommand("copy"); } catch (_) {}
    ta.remove();
    return copied;
  }

  async function copyField(input) {
    const value = input.value;
    input.focus();
    input.select();
    if (typeof input.setSelectionRange === "function") {
      input.setSelectionRange(0, value.length);
    }
    let copied = false;
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(value);
        copied = true;
      } catch (_) {}
    }
    if (!copied) {
      try { copied = document.execCommand("copy"); } catch (_) {}
    }
    if (!copied) copied = copyViaHiddenTextarea(value);
    input.focus();
    input.select();
    setModalStatus(copied ? "Copied to clipboard." : "Value selected. Press Ctrl+C to copy.");
  }

  function csvCell(value) {
    const s = String(value ?? "");
    if (/[",\n]/.test(s)) return '"' + s.replace(/"/g, '""') + '"';
    return s;
  }

  function downloadAccessKeyCSV(user, accessKeyID, secretAccessKey) {
    const csv = "access_key_id,secret_access_key\n" + csvCell(accessKeyID) + "," + csvCell(secretAccessKey) + "\n";
    const blob = new Blob([csv], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    const safeUser = String(user || "user").replace(/[^A-Za-z0-9._-]+/g, "_");
    a.href = url;
    a.download = "twister-" + safeUser + "-" + accessKeyID + ".csv";
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
    setModalStatus("CSV download started.");
  }

  function showAccessKeyModal(user, accessKeyID, secretAccessKey) {
    pendingKeyUser = user;
    keyModalID.value = accessKeyID || "";
    keyModalSecret.value = secretAccessKey || "";
    setModalStatus("");
    keyModal.classList.remove("hidden");
    keyModalSecret.focus();
    keyModalSecret.select();
  }

  async function closeAccessKeyModal() {
    keyModal.classList.add("hidden");
    keyModalID.value = "";
    keyModalSecret.value = "";
    pendingKeyUser = "";
    setModalStatus("");
    if (page === "iam") {
      try { await renderIAM(); } catch (err) { showBanner(err.message); }
    }
  }

  document.getElementById("key-modal-copy-id").addEventListener("click", () => copyField(keyModalID));
  document.getElementById("key-modal-copy-secret").addEventListener("click", () => copyField(keyModalSecret));
  document.getElementById("key-modal-download").addEventListener("click", () => {
    downloadAccessKeyCSV(pendingKeyUser, keyModalID.value, keyModalSecret.value);
  });
  document.getElementById("key-modal-close").addEventListener("click", () => { closeAccessKeyModal(); });

  function field(label, name, value) {
    const input = el("input", { name, value: value || "" });
    return el("label", null, [document.createTextNode(label), input]);
  }

  function selectField(label, name, options) {
    const sel = el("select", { name });
    for (const opt of options) sel.appendChild(el("option", { value: opt, text: opt }));
    return el("label", null, [document.createTextNode(label), sel]);
  }

  document.getElementById("login-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const errEl = document.getElementById("login-error");
    errEl.hidden = true;
    try {
      const res = await fetch("/console/api/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ password: document.getElementById("password").value }),
      });
      const data = await res.json();
      if (!res.ok || !data.ok) throw new Error(data.error || "login failed");
      csrf = data.csrf;
      document.getElementById("password").value = "";
      showApp();
    } catch (err) {
      errEl.hidden = false;
      errEl.textContent = err.message;
    }
  });

  document.getElementById("logout").addEventListener("click", async () => {
    try { await api("/console/api/logout", { method: "POST", body: "{}" }); } catch (_) {}
    csrf = "";
    showLogin();
  });

  (async () => {
    try {
      const data = await api("/console/api/session");
      csrf = data.csrf;
      showApp();
    } catch (_) {
      showLogin();
    }
  })();
})();
