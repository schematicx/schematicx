import type { Factory, Snapshot } from "../types";

// Go's own floors (web/src/fixtures/sample.ts), as the Go client's floorSnapshot draws them from its sample's map and
// work items; the `go-full` scene shows them instead of the old world's, for Go's Full floor, which the old world lacks.

/** GET /api/factories of Go's sample. */
export const GO_FACTORIES: Factory[] = [
  { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)" },
  { key: "minimal", name: "Minimal", letter: "M", color: "oklch(0.68 0.12 230)" },
];

/** Each of Go's floors in the old map's shape. */
export const GO_FLOORS: Record<string, Snapshot> = {
  "full": {
    "stations": [
      {
        "name": "build",
        "title": "Build",
        "agent": true
      },
      {
        "name": "implement",
        "title": "Implement",
        "agent": true
      },
      {
        "name": "merge",
        "title": "Merge",
        "agent": true
      },
      {
        "name": "review",
        "title": "Review",
        "agent": true
      },
      {
        "name": "triage",
        "title": "Triage",
        "agent": true,
        "entry": true,
        "triggers": [
          {
            "kind": "issue",
            "labels": [
              "factory:ready"
            ]
          }
        ]
      }
    ],
    "edges": [
      {
        "from": "build",
        "to": "review"
      },
      {
        "from": "merge",
        "to": "build",
        "outcome": "conflict"
      },
      {
        "from": "merge",
        "to": "end",
        "outcome": "merged"
      },
      {
        "from": "review",
        "to": "build",
        "outcome": "changes"
      },
      {
        "from": "review",
        "to": "merge",
        "outcome": "pass"
      },
      {
        "from": "triage",
        "to": "build"
      }
    ],
    "final": {
      "name": "end",
      "title": "Done"
    },
    "workItems": [
      {
        "id": "w-14",
        "ref": "w-14",
        "links": [
          {
            "tracker": "github",
            "key": "acme/billing#63",
            "url": "https://github.com/acme/billing/issues/63"
          }
        ],
        "title": "Export fails for invoices over 1,000 lines",
        "repo": "acme/billing",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "triage",
        "currentTitle": "Triage",
        "status": "running",
        "since": 1796304660000,
        "stations": {},
        "agents": [],
        "pullRequests": [],
        "subIssues": [],
        "number": 63
      },
      {
        "id": "w-13",
        "ref": "w-13",
        "links": [
          {
            "tracker": "github",
            "key": "acme/layout-studio#142",
            "url": "https://github.com/acme/layout-studio/issues/142"
          }
        ],
        "title": "Snap guides between frames",
        "repo": "acme/layout-studio",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "build",
        "currentTitle": "Build",
        "status": "running",
        "since": 1796304000000,
        "stations": {},
        "agents": [],
        "pullRequests": [],
        "subIssues": [],
        "number": 142
      },
      {
        "id": "w-11",
        "ref": "w-11",
        "links": [
          {
            "tracker": "github",
            "key": "acme/billing#57",
            "url": "https://github.com/acme/billing/issues/57"
          }
        ],
        "title": "Prorate seat changes mid-cycle",
        "repo": "acme/billing",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "build",
        "currentTitle": "Build",
        "status": "failed",
        "since": 1796294820000,
        "stations": {},
        "agents": [],
        "pullRequests": [],
        "subIssues": [],
        "number": 57
      },
      {
        "id": "w-10",
        "ref": "w-10",
        "links": [
          {
            "tracker": "github",
            "key": "acme/layout-studio#131",
            "url": "https://github.com/acme/layout-studio/issues/131"
          }
        ],
        "title": "Sort archived projects by date",
        "repo": "acme/layout-studio",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "triage",
        "currentTitle": "Triage",
        "status": "done",
        "since": 1796289300000,
        "stations": {},
        "agents": [],
        "pullRequests": [
          {
            "number": 133,
            "title": "",
            "url": "https://github.com/acme/layout-studio/pull/133",
            "merged": true,
            "spec": false
          }
        ],
        "subIssues": [],
        "number": 131
      },
      {
        "id": "w-8",
        "ref": "w-8",
        "links": [
          {
            "tracker": "github",
            "key": "acme/layout-studio#127",
            "url": "https://github.com/acme/layout-studio/issues/127"
          }
        ],
        "title": "Fix the typo in the onboarding guide",
        "repo": "acme/layout-studio",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "docs",
        "currentTitle": "Docs",
        "status": "done",
        "since": 1796223900000,
        "stations": {},
        "agents": [],
        "pullRequests": [],
        "subIssues": [],
        "number": 127
      },
      {
        "id": "w-7",
        "ref": "w-7",
        "links": [
          {
            "tracker": "github",
            "key": "acme/layout-studio#119",
            "url": "https://github.com/acme/layout-studio/issues/119"
          }
        ],
        "title": "Retry flaky uploads",
        "repo": "acme/layout-studio",
        "route": [
          "Triage",
          "Build",
          "Implement",
          "Review",
          "Merge",
          "Approval",
          "Docs"
        ],
        "currentStation": "build",
        "currentTitle": "Build",
        "status": "failed",
        "since": 1796200200000,
        "stations": {},
        "agents": [],
        "pullRequests": [],
        "subIssues": [],
        "number": 119
      }
    ]
  },
  "minimal": {
    "stations": [
      {
        "name": "answer",
        "title": "Answer",
        "agent": true,
        "entry": true,
        "triggers": [
          {
            "kind": "issue",
            "labels": [
              "ready"
            ]
          }
        ]
      }
    ],
    "edges": [
      {
        "from": "answer",
        "to": "end"
      }
    ],
    "final": {
      "name": "end",
      "title": "Done"
    },
    "workItems": [
      {
        "id": "w-12",
        "ref": "w-12",
        "links": [
          {
            "tracker": "github",
            "key": "acme/layout-studio#138",
            "url": "https://github.com/acme/layout-studio/issues/138"
          }
        ],
        "title": "Document the new grid settings",
        "repo": "acme/layout-studio",
        "route": [
          "Build",
          "Docs"
        ],
        "currentStation": "docs",
        "currentTitle": "Docs",
        "status": "done",
        "since": 1796299320000,
        "stations": {},
        "agents": [],
        "pullRequests": [
          {
            "number": 139,
            "title": "",
            "url": "https://github.com/acme/layout-studio/pull/139",
            "merged": false,
            "spec": false
          }
        ],
        "subIssues": [],
        "number": 138
      },
      {
        "id": "w-9",
        "ref": "w-9",
        "links": [
          {
            "tracker": "github",
            "key": "acme/billing#52",
            "url": "https://github.com/acme/billing/issues/52"
          }
        ],
        "title": "Add a CSV export to the invoice list",
        "repo": "acme/billing",
        "route": [
          "Build",
          "Docs"
        ],
        "currentStation": "build",
        "currentTitle": "Build",
        "status": "done",
        "since": 1796229600000,
        "stations": {},
        "agents": [],
        "pullRequests": [
          {
            "number": 58,
            "title": "",
            "url": "https://github.com/acme/billing/pull/58",
            "merged": false,
            "spec": false
          }
        ],
        "subIssues": [],
        "number": 52,
        "waitingFor": "pr_merged",
        "waitingPr": 58
      }
    ]
  }
};
