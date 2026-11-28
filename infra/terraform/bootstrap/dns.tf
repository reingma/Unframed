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
