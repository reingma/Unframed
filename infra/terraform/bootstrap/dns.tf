// The zone and its delegation moved here from environments/production; the
// import blocks adopt them without recreation, so the nameservers stay valid.
locals {
  blog_ns_record_ids = ["TODO_RECORD_ID_0", "TODO_RECORD_ID_1", "TODO_RECORD_ID_2", "TODO_RECORD_ID_3"]
}

import {
  to = aws_route53_zone.blog
  id = "TODO_ZONE_ID"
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
