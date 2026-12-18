package demo;

import static org.assertj.core.api.Assertions.*;

import io.orvex.spring.*;
import jakarta.persistence.*;
import java.util.*;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.*;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Transactional;

@org.springframework.test.annotation.DirtiesContext
@SpringBootTest(classes = JpaTest.App.class, properties = "orvex.versions.Order=19")
class JpaTest {
  @Entity
  @Table(name = "spring_sales")
  public static class Sale {
    @Id public String id;
    public int amount;

    public Sale() {}
  }

  @Configuration
  @EnableAutoConfiguration
  static class App {
    @Bean
    Orders orders() {
      return new Orders();
    }
  }

  static class Orders {
    @PersistenceContext EntityManager em;

    @Transactional
    @OrvexProcess(process = "Order", variables = "#p1")
    public Sale submit(String id, Map<String, Integer> inputs) {
      var sale = new Sale();
      sale.id = id;
      sale.amount = inputs.get("amount");
      em.persist(sale);
      em.flush();
      return sale;
    }
  }

  @Autowired Orders orders;
  @Autowired JdbcTemplate db;
  @Autowired OrvexOutbox outbox;

  @Test
  void atomic() {
    db.execute("create table if not exists spring_sales(id text primary key,amount integer)");
    var id = UUID.randomUUID().toString();
    String key = "Order/" + id;
    orders.submit(id, Map.of("amount", 35));
    assertThat(outbox.status(key).state()).isEqualTo("PENDING");
    assertThat(
            db.queryForObject(
                "select version from orvex.starts where request_key=?", Long.class, key))
        .isEqualTo(19);
    db.update("update orvex.starts set state='DEAD' where request_key=?", key);
    db.update(
        "insert into orvex.starts(tenant,request_key,process,version,business_key,variables,state)"
            + " values('spring',?,'Order',19,?,'{}','DEAD')",
        key + "x",
        id + "x");
    assertThatThrownBy(() -> orders.submit(id + "x", Map.of("amount", 50)))
        .isInstanceOf(IllegalArgumentException.class);
    assertThat(
            db.queryForObject(
                "select count(*) from spring_sales where id=?", Integer.class, id + "x"))
        .isZero();
  }
}
