output "blog_zone_id" {
  value = aws_route53_zone.blog.zone_id
}

output "blog_nameservers" {
  value = aws_route53_zone.blog.name_servers
}

output "blog_domain" {
  value = aws_route53_zone.blog.name
}
