// The zone and its delegation moved here from environments/production; the
// import blocks adopt them without recreation, so the nameservers stay valid.
locals {
  blog_ns_record_ids = [
    "8564fc6d52bb4a620881c2bc61dccdbc",
    "056c84ae16dd7cf089fab9b5a17491ff",
    "3ee385bf9ca4619de887464c9d4ecd30",
    "4ff9903aeb27f1e2dd0856d8f644a7e4",
  ]
}

import {
  to = aws_route53_zone.blog
  id = "Z02878412XCX0SPB19V4N"
}

import {
  for_each = { for i, id in local.blog_ns_record_ids : id => i }
  to       = cloudflare_dns_record.blog_ns[each.value]
  id       = "${var.cloudflare_zone_id}/${each.key}"
}

resource "aws_route53_zone" "blog" {
  name    = "blog.unframedworks.com"
  comment = "Unframed blog public DNS"

  lifecycle {
    prevent_destroy = true
  }
}

resource "cloudflare_dns_record" "blog_ns" {
  count = 4

  zone_id = var.cloudflare_zone_id
  name    = "blog.unframedworks.com"
  type    = "NS"
  ttl     = 300
  proxied = false

  content = aws_route53_zone.blog.name_servers[count.index]

  lifecycle {
    prevent_destroy = true
  }
}
