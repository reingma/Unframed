data "aws_caller_identity" "current" {}

// Adopts the budget created by hand in ENG-61.
import {
  to = aws_budgets_budget.monthly
  id = "${data.aws_caller_identity.current.account_id}:TODO_BUDGET_NAME"
}

resource "aws_budgets_budget" "monthly" {
  name         = "TODO_BUDGET_NAME"
  budget_type  = "COST"
  limit_amount = "TODO_AMOUNT"
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 80
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = var.budget_alert_emails
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = var.budget_alert_emails
  }
}
