package naming

import "testing"

func TestService(t *testing.T) {
	cases := map[string]string{
		"Build an employee service that stores leave requests":        "employee-service",
		"Create a REST API for customer orders":                       "customer-orders-api",
		"A payment gateway microservice":                              "payment-gateway",
		"Spring Boot API for leave requests":                          "leave-requests-api",
		"I want to manage inventory and suppliers":                    "inventory-suppliers-service",
		"Order tracking app with notifications":                       "order-tracking-app",
		"Build a simple CRUD service":                                 "",
		"":                                                            "",
		"Card upgrade worker that consumes Fiserv files from a queue": "card-upgrade-worker",
	}
	for in, want := range cases {
		if got := Service(in); got != want {
			t.Errorf("Service(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBranch(t *testing.T) {
	cases := []struct{ ticket, prompt, want string }{
		{"PAY-42", "Add retry to Fiserv client!", "feature/pay-42-add-retry-fiserv-client"},
		{"", "Health check", "feature/health-check"},
		{"", "Add an endpoint that returns the list of employees in a department with paging", "feature/add-endpoint-returns-list-employees"},
		{"EMP-7", "", "feature/emp-7"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := Branch(c.ticket, c.prompt); got != c.want {
			t.Errorf("Branch(%q, %q) = %q, want %q", c.ticket, c.prompt, got, c.want)
		}
	}
}
