// The zone and its delegation now belong to the bootstrap root. These blocks
// drop them from this state without destroying them; delete this file and the
// Cloudflare provider once the apply has run.
removed {
  from = aws_route53_zone.blog

  lifecycle {
    destroy = false
  }
}

removed {
  from = cloudflare_dns_record.blog_ns

  lifecycle {
    destroy = false
  }
}
